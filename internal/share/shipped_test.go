package share

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Rethunk-Tech/mortar/internal/profile"
)

func TestOnlyEditedSettingsFilesTravel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mod := filepath.Join(dir, "k", "Mod", "i18n")
	if err := os.MkdirAll(mod, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"default.json": "shipped", "it's.json": "shipped", "de.json": "edited"} {
		if err := os.WriteFile(filepath.Join(mod, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, skipped, err := ReadConfigs(dir, "k", profile.Component{Folder: "Mod"}, func(rel string, data []byte) bool {
		return string(data) == "shipped" && filepath.Dir(filepath.FromSlash(rel)) == filepath.Join("Mod", "i18n")
	})
	if err != nil || len(skipped) != 0 || len(found) != 1 || found[0].Path != "i18n/de.json" {
		t.Fatalf("found = %v, skipped = %v, err = %v", found, skipped, err)
	}
}
