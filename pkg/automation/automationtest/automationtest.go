// Package automationtest helps tests start automations.
package automationtest

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/massdriver-cloud/massdriver-automations/pkg/automation"
)

// Config returns the config of the automation name from the file at path, which holds only that automation's
// section. A missing file is an empty config.
func Config(t testing.TB, name, path string) automation.Config {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return automation.SectionConfig(path, name, b)
}
