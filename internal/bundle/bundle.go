// Package bundle prepares untrusted MDZip content for native gh attachments.
package bundle

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	mdzip "github.com/mdzip-project/mdzip-core-go"
)

const (
	maxArchiveBytes = 128 << 20
	maxEntryBytes   = 100 << 20
	maxTotalBytes   = 256 << 20
	maxMarkdown     = 1 << 20
	maxManifest     = 256 << 10
	maxEntries      = 4096
	maxRatio        = 200
)

type Prepared struct {
	BodyFile    string
	Attachments []string
	directory   string
}

func (p *Prepared) Close() error { return os.RemoveAll(p.directory) }

type asset struct {
	entry  string
	staged string
}

func Prepare(filename string) (_ *Prepared, result error) {
	raw, err := readArchive(filename)
	if err != nil {
		return nil, err
	}
	if err := checkLimits(raw); err != nil {
		return nil, err
	}
	archive, err := mdzip.OpenBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid MDZip: %w", err)
	}
	entry, err := archive.EntryPoint()
	if err != nil {
		return nil, fmt.Errorf("resolve entry point: %w", err)
	}
	sizes := make(map[string]uint64)
	for _, file := range archive.Entries() {
		sizes[file.Name] = file.Size
	}
	if sizes[entry] > maxMarkdown {
		return nil, fmt.Errorf("entry-point Markdown exceeds 1 MiB")
	}
	body, err := archive.ReadText(entry)
	if err != nil {
		return nil, err
	}
	var assets []asset
	byEntry := make(map[string]string)
	rewritten, err := rewriteMarkdown(body, func(destination string) (string, error) {
		link, err := archive.Resolve(entry, destination)
		if err != nil {
			return "", err
		}
		if link.Kind != mdzip.LinkInternal {
			return "", fmt.Errorf("local reference %q is not a regular file inside the archive (%s)", destination, link.Reason)
		}
		if link.Entry == entry && link.Fragment != "" {
			fragment, err := url.PathUnescape(link.Fragment)
			if err != nil {
				return "", fmt.Errorf("invalid self-link fragment %q: %w", link.Fragment, err)
			}
			return "#" + url.PathEscape(fragment), nil
		}
		if err := checkMedia(link.Entry, sizes[link.Entry]); err != nil {
			return "", err
		}
		if existing, ok := byEntry[link.Entry]; ok {
			return existing, nil
		}
		if len(assets) >= 50 {
			return "", fmt.Errorf("the Markdown references more than the native limit of 50 media files")
		}
		staged := fmt.Sprintf("assets/%03d/%s", len(assets), path.Base(link.Entry))
		encoded := encodePath(staged)
		byEntry[link.Entry] = encoded
		assets = append(assets, asset{entry: link.Entry, staged: staged})
		return encoded, nil
	})
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "gh-mdzip-")
	if err != nil {
		return nil, err
	}
	prepared := &Prepared{BodyFile: filepath.Join(dir, "body.md"), directory: dir}
	defer func() {
		if result != nil {
			result = errors.Join(result, prepared.Close())
		}
	}()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	if err := root.Mkdir("assets", 0700); err != nil {
		return nil, err
	}
	for _, file := range assets {
		data, err := archive.ReadFile(file.entry)
		if err != nil {
			return nil, err
		}
		if err := root.Mkdir(filepath.FromSlash(path.Dir(file.staged)), 0700); err != nil {
			return nil, err
		}
		if err := root.WriteFile(filepath.FromSlash(file.staged), data, 0600); err != nil {
			return nil, fmt.Errorf("stage media %q: %w", file.entry, err)
		}
		prepared.Attachments = append(prepared.Attachments, filepath.Join(dir, filepath.FromSlash(file.staged)))
	}
	if err := root.WriteFile("body.md", []byte(rewritten), 0600); err != nil {
		return nil, err
	}
	return prepared, nil
}

func readArchive(filename string) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("MDZip must be a regular file, not a symlink, directory, or device")
	}
	if info.Size() > maxArchiveBytes {
		return nil, fmt.Errorf("compressed MDZip exceeds 128 MiB")
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return nil, fmt.Errorf("MDZip changed while being opened")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxArchiveBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxArchiveBytes {
		return nil, fmt.Errorf("compressed MDZip exceeds 128 MiB")
	}
	return data, nil
}

func checkLimits(data []byte) error {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("invalid ZIP: %w", err)
	}
	if len(z.File) > maxEntries {
		return fmt.Errorf("MDZip exceeds %d archive entries", maxEntries)
	}
	var total uint64
	for _, f := range z.File {
		if !f.Mode().IsRegular() && !f.Mode().IsDir() {
			return fmt.Errorf("archive entry %q is a symlink or special file", f.Name)
		}
		if f.UncompressedSize64 > maxEntryBytes || f.CompressedSize64 > maxArchiveBytes {
			return fmt.Errorf("archive entry %q exceeds the 100 MiB entry limit", f.Name)
		}
		if f.UncompressedSize64 > maxTotalBytes-total {
			return fmt.Errorf("MDZip exceeds 256 MiB of uncompressed data")
		}
		total += f.UncompressedSize64
		if f.UncompressedSize64 > 1<<20 &&
			(f.CompressedSize64 == 0 || f.UncompressedSize64 > f.CompressedSize64*maxRatio) {
			return fmt.Errorf("archive entry %q exceeds the 200:1 compression limit", f.Name)
		}
		if f.Name == "manifest.json" && f.UncompressedSize64 > maxManifest {
			return fmt.Errorf("manifest.json exceeds 256 KiB")
		}
	}
	return nil
}

func isVideo(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp4", ".mov", ".webm":
		return true
	}
	return false
}

func checkMedia(name string, size uint64) error {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".mp4", ".mov", ".webm":
	default:
		return fmt.Errorf("referenced file %q is not a supported image or video (png, jpg, jpeg, gif, webp, svg, mp4, mov, webm)", name)
	}
	if size == 0 {
		return fmt.Errorf("referenced media %q is empty", name)
	}
	if !isVideo(name) && size > 10<<20 {
		return fmt.Errorf("referenced image %q exceeds the native 10 MiB limit", name)
	}
	return nil
}

func encodePath(name string) string {
	segments := strings.Split(name, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	return strings.Join(segments, "/")
}
