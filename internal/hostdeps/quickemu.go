package hostdeps

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// QuickemuVersion is the one quickemu release vmgen fetches. It is pinned because the generated .conf files and the bash code target the
// 4.9.x scripts; a future rewrite of quickemu must not be picked up by accident. To bump it: change the tag, then recompute both hashes with
// curl -fsSL https://raw.githubusercontent.com/quickemu-project/quickemu/TAG/quickemu | sha256sum   (and the same for quickget).
const QuickemuVersion = "4.9.9"

// The release publishes no checksums, so the hashes of the two scripts at that tag are pinned here instead.
var quickemuSHA256 = map[string]string{
	"quickemu": "fe3aeb959d57718e8a5e106dec40379c2398d7310a5f4a73a404e5c40d74237c",
	"quickget": "c8448e4a22c21e6f05cf390e1a95b5b0e853ef6074fc8f918d42deb11b0e04fd",
}

// FetchQuickemu downloads the pinned quickemu and quickget scripts into ToolsDir()/bin. Nothing is written unless both match their hash.
func FetchQuickemu(log func(string)) error {
	client := &http.Client{Timeout: 2 * time.Minute}
	files := []string{"quickemu", "quickget"}
	data := map[string][]byte{}
	for _, name := range files {
		url := "https://raw.githubusercontent.com/quickemu-project/quickemu/" + QuickemuVersion + "/" + name
		log("downloading " + name + " " + QuickemuVersion)
		resp, err := client.Get(url)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return fmt.Errorf("the quickemu release %s has no %s script", QuickemuVersion, name)
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("downloading %s failed: HTTP %d", url, resp.StatusCode)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != quickemuSHA256[name] {
			return fmt.Errorf("the download worked, but %s does not match the checksum pinned for quickemu %s (got %s), so nothing was installed. "+
				"This is not a network problem: the file at that tag changed, or QuickemuVersion was bumped without updating both hashes in internal/hostdeps/quickemu.go", name, QuickemuVersion, got)
		}
		data[name] = b
	}
	bin := filepath.Join(ToolsDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	for _, name := range files {
		dst := filepath.Join(bin, name)
		if err := os.WriteFile(dst+".tmp", data[name], 0o755); err != nil {
			return err
		}
		if err := os.Rename(dst+".tmp", dst); err != nil {
			return err
		}
	}
	return nil
}
