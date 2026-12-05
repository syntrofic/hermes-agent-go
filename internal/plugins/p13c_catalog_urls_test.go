package plugins

import "testing"

func TestIsAllowedImageURLParity(t *testing.T) {
	ok := []string{
		"https://raw.githubusercontent.com/TESTONLY/x/main/img.png",
		"https://github.com/TESTONLY/x/raw/main/img.png",
		"https://user-images.githubusercontent.com/1/x.png",
		"https://private-user-images.githubusercontent.com/1/x.png",
	}
	bad := []string{
		"",
		"http://raw.githubusercontent.com/TESTONLY/x.png",
		"https://example.invalid/TESTONLY.png",
		"https://evil.com/raw.githubusercontent.com/x.png",
		"javascript:alert(1)",
		"data:image/png;base64,xx",
		"https:///nohost",
		"not a url",
	}
	for _, u := range ok {
		if !isAllowedImageURL(u) {
			t.Fatalf("want allow %q", u)
		}
	}
	for _, u := range bad {
		if isAllowedImageURL(u) {
			t.Fatalf("want reject %q", u)
		}
	}
}

func TestIsHTTPSURLParity(t *testing.T) {
	ok := []string{
		"https://docs.example.test/TESTONLY",
		"https://github.com/TESTONLY/x#readme",
	}
	bad := []string{
		"",
		"http://docs.example.test/x",
		"javascript:alert(1)",
		"data:text/html,hi",
		"https:///nohost",
		"ftp://example.test/x",
	}
	for _, u := range ok {
		if !isHTTPSURL(u) {
			t.Fatalf("want allow %q", u)
		}
	}
	for _, u := range bad {
		if isHTTPSURL(u) {
			t.Fatalf("want reject %q", u)
		}
	}
}

func TestEntryFromMappingImageDocsScreenshots(t *testing.T) {
	goodImg := "https://raw.githubusercontent.com/TESTONLY/repo/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/card.png"
	badImg := "https://cdn.example.invalid/TESTONLY.png"
	goodDocs := "https://docs.example.test/TESTONLY"
	badDocs := "http://docs.example.test/TESTONLY"
	raw := map[string]any{
		"name":        "testonly-urls",
		"repo":        "https://example.invalid/TESTONLY/urls.git",
		"sha":         "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"description": "d",
		"maintainer":  "TESTONLY",
		"tier":        "community",
		"category":    "tools",
		"image":       goodImg,
		"docs_url":    goodDocs,
		"screenshots": []any{goodImg, badImg, "https://github.com/TESTONLY/x/raw/main/s.png"},
	}
	e, ok := entryFromMapping(raw)
	if !ok {
		t.Fatal("parse")
	}
	if e.Image != goodImg {
		t.Fatalf("image %q", e.Image)
	}
	if e.DocsURL != goodDocs {
		t.Fatalf("docs %q", e.DocsURL)
	}
	if len(e.Screenshots) != 2 || e.Screenshots[0] != goodImg {
		t.Fatalf("screenshots %#v", e.Screenshots)
	}

	raw["image"] = badImg
	raw["docs_url"] = badDocs
	raw["screenshots"] = []any{badImg}
	e, ok = entryFromMapping(raw)
	if !ok {
		t.Fatal("parse2")
	}
	if e.Image != "" || e.DocsURL != "" || e.Screenshots != nil {
		t.Fatalf("want cleared: image=%q docs=%q shots=%#v", e.Image, e.DocsURL, e.Screenshots)
	}
}
