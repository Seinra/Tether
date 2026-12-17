package version_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type pinManifest struct {
	SchemaVersion int    `json:"schema_version"`
	Version       string `json:"version"`
	Asset         string `json:"asset"`
	URL           string `json:"url"`
	SHA256        string `json:"sha256"`
}

// TestReleaseManifestScript pins scripts/release-manifest.sh: given a
// version, an asset file, and its download URL, it emits the exact
// pin triple consumers embed (version/url/sha256) plus asset name
// and schema_version. The expected sha is computed here with
// crypto/sha256, independently of the script's sha256sum call.
// Skips cleanly where bash or sha256sum are unavailable (the script
// targets the documented release process on dev/CI shells).
func TestReleaseManifestScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum not on PATH")
	}
	script := filepath.Join("..", "scripts", "release-manifest.sh")
	if _, err := os.Stat(script); err != nil {
		t.Fatalf("release-manifest script: %v", err)
	}

	dir := t.TempDir()
	asset := filepath.Join(dir, "tether.exe")
	payload := []byte("fake tether binary payload for manifest pin test\n")
	if err := os.WriteFile(asset, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])
	const (
		wantVersion = "v9.9.9-test"
		wantURL     = "https://example.invalid/releases/download/v9.9.9-test/tether.exe"
	)

	cmd := exec.Command("bash", script, wantVersion, asset, wantURL)
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			t.Fatalf("release-manifest.sh: exit %d (%s)", exitErr.ExitCode(), out)
		}
		t.Fatalf("release-manifest.sh: %v", err)
	}
	var got pinManifest
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("manifest is not valid JSON: %v\n%s", err, out)
	}
	if got.SchemaVersion != 1 {
		t.Errorf("schema_version = %d, want 1", got.SchemaVersion)
	}
	if got.Version != wantVersion {
		t.Errorf("version = %q, want %q", got.Version, wantVersion)
	}
	if got.Asset != "tether.exe" {
		t.Errorf("asset = %q, want tether.exe", got.Asset)
	}
	if got.URL != wantURL {
		t.Errorf("url = %q, want %q", got.URL, wantURL)
	}
	if got.SHA256 != wantSHA {
		t.Errorf("sha256 = %q, want %q (computed independently)", got.SHA256, wantSHA)
	}
}
