package bundle

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BagToad/gh-mdzip/internal/fixtures"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := fixtures.Files.ReadFile("testdata/" + name + ".mdz")
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "document # 雪.mdz")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestPrepareEmbeddedArchives(t *testing.T) {
	for _, test := range []struct {
		name        string
		attachments int
		contains    string
	}{
		{"manifest", 3, "# MDZip field report"},
		{"image", 1, "**formatted**"},
		{"video", 1, "![A generated color clip]"},
		{"text", 0, "Only a body.\n"},
		{"single", 0, "The only content document.\n"},
		{"special-paths", 6, "a%23b.png"},
		{"entities", 1, "a&copy.png"},
		{"blockquote", 1, `> [shot]: assets/000/checker.png "Quoted title"`},
		{"self-links", 0, "[jump](#part%20one)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			prepared, err := Prepare(fixture(t, test.name))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := prepared.Close(); err != nil {
					t.Error(err)
				}
			})
			if len(prepared.Attachments) != test.attachments {
				t.Fatalf("attachments: got %d, want %d", len(prepared.Attachments), test.attachments)
			}
			body, err := os.ReadFile(prepared.BodyFile)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), test.contains) {
				t.Fatalf("body does not contain %q:\n%s", test.contains, body)
			}
			for _, name := range prepared.Attachments {
				info, err := os.Stat(name)
				if err != nil || info.Size() == 0 {
					t.Fatalf("missing or empty staged media: %s (%v)", name, err)
				}
				if !strings.HasPrefix(name, prepared.directory+string(os.PathSeparator)) {
					t.Fatalf("staged file escapes private directory: %s", name)
				}
			}
			if test.name == "manifest" {
				if strings.Contains(string(body), "This is not the selected entry") ||
					!strings.Contains(string(body), "![not uploaded](missing.png)") {
					t.Fatalf("entry selection or code preservation failed:\n%s", body)
				}
				if test.name == "self-links" {
					for _, expected := range []string{"[punctuation](#part%29one)", "[encoded](#part%20one)"} {
						if !strings.Contains(string(body), expected) {
							t.Fatalf("self-link quoting changed: %s", body)
						}
					}
				}
				if test.name == "entities" {
					if filepath.Base(prepared.Attachments[0]) != "a&copy.png" {
						t.Fatal("an otherwise-unreferenced entity-like filename was uploaded")
					}
					archiveData, err := fixtures.Files.ReadFile("testdata/entities.mdz")
					if err != nil {
						t.Fatal(err)
					}
					archive, err := zip.NewReader(bytes.NewReader(archiveData), int64(len(archiveData)))
					if err != nil {
						t.Fatal(err)
					}
					for _, file := range archive.File {
						if file.Name == "media/a&copy.png" {
							reader, err := file.Open()
							if err != nil {
								t.Fatal(err)
							}
							want, err := io.ReadAll(reader)
							if err != nil {
								t.Fatal(err)
							}
							if err := reader.Close(); err != nil {
								t.Fatal(err)
							}
							got, err := os.ReadFile(prepared.Attachments[0])
							if err != nil || !bytes.Equal(got, want) {
								t.Fatal("literal filename staged the wrong image bytes")
							}
						}
					}
				}
				if _, err := os.Stat(filepath.Join(prepared.directory, "AGENTS.md")); !os.IsNotExist(err) {
					t.Fatal("support files were extracted")
				}
			}
			if err := prepared.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(prepared.directory); !os.IsNotExist(err) {
				t.Fatal("private staging directory was not removed")
			}
		})
	}
}

func TestRejectEmbeddedArchives(t *testing.T) {
	for _, test := range []struct{ name, message string }{
		{"ambiguous", "entry point"},
		{"missing-entry", "missing.md"},
		{"unsupported", "not a supported image or video"},
		{"missing-media", "not a regular file inside"},
		{"outside", "not a regular file inside"},
		{"traversal", "invalid MDZip"},
		{"symlink", "symlink or special"},
		{"duplicate", "invalid MDZip"},
		{"invalid-manifest", "invalid MDZip"},
		{"raw-html", "use Markdown"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := Prepare(fixture(t, test.name))
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("got %v, want error containing %q", err, test.message)
			}
		})
	}
}

func TestArchiveResourceLimits(t *testing.T) {
	for _, test := range []struct {
		name    string
		headers []zip.FileHeader
		message string
	}{
		{"entry", []zip.FileHeader{{Name: "large.mp4", UncompressedSize64: maxEntryBytes + 1}}, "100 MiB"},
		{"total", []zip.FileHeader{
			{Name: "one.mp4", UncompressedSize64: maxEntryBytes, CompressedSize64: maxEntryBytes},
			{Name: "two.mp4", UncompressedSize64: maxEntryBytes, CompressedSize64: maxEntryBytes},
			{Name: "three.mp4", UncompressedSize64: maxEntryBytes, CompressedSize64: maxEntryBytes},
		}, "256 MiB"},
		{"manifest", []zip.FileHeader{{Name: "manifest.json", UncompressedSize64: maxManifest + 1}}, "256 KiB"},
		{"ratio", []zip.FileHeader{{Name: "bomb", UncompressedSize64: (1 << 20) + 1, CompressedSize64: 1}}, "200:1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := checkLimits(rawHeaders(t, test.headers))
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("got %v, want %q", err, test.message)
			}
		})
	}
	headers := make([]zip.FileHeader, maxEntries+1)
	for i := range headers {
		headers[i].Name = fmt.Sprintf("entry-%d", i)
	}
	if err := checkLimits(rawHeaders(t, headers)); err == nil {
		t.Fatal("excessive entry count accepted")
	}
	if err := checkLimits(rawHeaders(t, headers[:maxEntries])); err != nil {
		t.Fatalf("inclusive entry-count boundary rejected: %v", err)
	}
}

func rawHeaders(t *testing.T, headers []zip.FileHeader) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for _, header := range headers {
		header.SetMode(0600)
		if _, err := writer.CreateRaw(&header); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestOuterFileSafety(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		target := fixture(t, "image")
		link := filepath.Join(t.TempDir(), "linked.mdz")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if _, err := Prepare(link); err == nil || !strings.Contains(err.Error(), "regular file") {
			t.Fatalf("symlink accepted: %v", err)
		}
	})
	t.Run("compressed bound", func(t *testing.T) {
		filename := filepath.Join(t.TempDir(), "large.mdz")
		file, err := os.Create(filename)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(maxArchiveBytes + 1); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := Prepare(filename); err == nil || !strings.Contains(err.Error(), "128 MiB") {
			t.Fatalf("oversized compressed archive accepted: %v", err)
		}
	})
}
