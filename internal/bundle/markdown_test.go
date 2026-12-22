package bundle

import (
	"strings"
	"testing"
)

func TestRewriteMarkdown(t *testing.T) {
	for _, test := range []struct{ name, input, want string }{
		{"inline", `![**alt**](image.png "title")`, `![**alt**](assets/image.png "title")`},
		{"angle", `![alt](<space name.png> 'title')`, `![alt](assets/space%20name.png 'title')`},
		{"escaped", `![alt](a\(b\).png)`, `![alt](assets/a%28b%29.png)`},
		{"entity", `![alt](a&amp;b.png)`, `![alt](assets/a&b.png)`},
		{"literal entity-like filename", `![alt](a&copy.png)`, `![alt](assets/a&copy.png)`},
		{"literal entity-like reference", "[id]\n\n[id]: a&copy.png\n", "[id]\n\n[id]: assets/a&copy.png\n"},
		{"escaped entity-like filename", `![alt](a\&copy;.png)`, `![alt](assets/a&copy%3B.png)`},
		{"entity decoded once", `![alt](a&#38;amp;.png)`, `![alt](assets/a&amp%3B.png)`},
		{"code", "`![x](no.png)`\n\n```md\n![x](no.png)\n```\n", "`![x](no.png)`\n\n```md\n![x](no.png)\n```\n"},
		{"reference", "![**alt**][id]\n\n[id]: image.png \"title\"\n", "![**alt**][id]\n\n[id]: assets/image.png \"title\"\n"},
		{"collapsed", "[id][]\n\n[id]: image.png\n", "[id][]\n\n[id]: assets/image.png\n"},
		{"shortcut", "[id]\n\n[id]: image.png\n", "[id]\n\n[id]: assets/image.png\n"},
		{"unused definition", "[unused]: missing.txt\n", "[unused]: missing.txt\n"},
		{"nested", `[![alt](image.png)](https://mdzip.org/)`, `[![alt](assets/image.png)](https://mdzip.org/)`},
		{"code bracket", "![a `]` b](image.png)", "![a `]` b](assets/image.png)"},
		{"multiline definition", "[id]\n\n[id]:\n  image.png\n", "[id]\n\n[id]: assets/image.png\n"},
		{"blockquote definition", "> [id]\n>\n> [id]:\n>   image.png\n", "> [id]\n>\n> [id]: assets/image.png\n"},
		{"external", "![a](https://example.com/image.png)\n\n[mail](mailto:a@example.com)\n\n[anchor](#part)", "![a](https://example.com/image.png)\n\n[mail](mailto:a@example.com)\n\n[anchor](#part)"},
		{"external reference video", "![clip][id]\n\n[id]: https://example.com/clip.mp4\n", "![clip][id]\n\n[id]: https://example.com/clip.mp4\n"},
		{"remote HTML", `<img src="https://example.com/image.png" width="20">`, `<img src="https://example.com/image.png" width="20">`},
		{"HTML comment", "<!-- ![not media](missing.png) -->", "<!-- ![not media](missing.png) -->"},
		{"table", "| Image |\n| --- |\n| ![alt](image.png) |\n", "| Image |\n| --- |\n| ![alt](assets/image.png) |\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := rewriteMarkdown(test.input, func(destination string) (string, error) {
				return "assets/" + encodePath(destination), nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

func TestUnsupportedMarkdownReferences(t *testing.T) {
	for _, input := range []string{
		"![clip][id]\n\n[id]: clip.mp4\n",
		`<img src="image.png">`,
		`<a href="data.csv">data</a>`,
		`<video poster="image.png"></video>`,
		`<img srcset="image.png 2x">`,
		`![local](file:///etc/secret.png)`,
		`![local](C:/secret.png)`,
	} {
		if _, err := rewriteMarkdown(input, func(string) (string, error) { return "asset", nil }); err == nil {
			t.Errorf("unsupported reference accepted: %s", input)
		}
	}
}

func FuzzRewriteMarkdown(f *testing.F) {
	for _, seed := range []string{"![a](a.png)", "[a]\n\n[a]: a.png\n", "![`[]`](a(b).png)", "<img src='a.png'>"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		if len(input) > 65536 {
			t.Skip()
		}
		_, _ = rewriteMarkdown(input, func(destination string) (string, error) {
			return "assets/" + encodePath(strings.TrimSpace(destination)), nil
		})
	})
}
