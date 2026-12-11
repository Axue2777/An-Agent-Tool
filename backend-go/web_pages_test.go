package main

import (
	"strings"
	"testing"
)

func TestPublicWebURLRejectsLocalAndPrivateTargets(t *testing.T) {
	for _, input := range []string{
		"file:///etc/passwd", "http://127.0.0.1:8000/", "http://localhost/",
		"http://192.168.1.1/", "http://169.254.169.254/",
		"http://[::1]/", "https://user:pass@example.com/",
	} {
		if _, err := publicWebURL(input); err == nil {
			t.Errorf("accepted local or unsafe URL: %s", input)
		}
	}
	if _, err := publicWebURL("https://example.com/article"); err != nil {
		t.Fatal(err)
	}
}

func TestPageTextOmitsScriptsAndDecodesEntities(t *testing.T) {
	title, content := pageText(`<html><head><title>A &amp; B</title><style>secret-style</style></head>` +
		`<body><h1>Vue &amp; Go</h1><script>secret-script</script><p>正文</p></body></html>`)
	if title != "A & B" || !strings.Contains(content, "Vue & Go") ||
		!strings.Contains(content, "正文") || strings.Contains(content, "secret") {
		t.Fatalf("unexpected page extraction: %q %q", title, content)
	}
}
