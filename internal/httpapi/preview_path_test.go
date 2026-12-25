package httpapi

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNestedPreviewAsset(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "static"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "static", "main.css"), []byte("body{}"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := NewFileAPI(nil, nil, "", "")
	grant := previewGrant{dir: dir, dirInfo: info, entry: "index.html", assets: true}
	f, _ := api.openPreview(grant, "static/main.css", previewAssetTypes[".css"])
	if f == nil {
		t.Fatal("nested stylesheet rejected")
	}
	f.Close()
	for _, name := range []string{"static\\main.css", "static/../main.css", "static/.env", "//host"} {
		if previewRelativePath(name) {
			t.Errorf("accepted unsafe URL %q", name)
		}
	}
}
