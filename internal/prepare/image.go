package prepare

import (
	"archive/tar"
	"easydeploy/internal/artifact"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Inspect the Docker save manifest without extracting untrusted paths.
func CheckImage(src io.Reader, tag, digest, arch string) error {
	t := tar.NewReader(src)
	var found bool
	var records []struct {
		Config   string
		RepoTags []string
	}
	id := strings.TrimPrefix(digest, "sha256:")
	for {
		h, e := t.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		switch h.Name {
		case "manifest.json":
			if records != nil || json.NewDecoder(io.LimitReader(t, 1<<20)).Decode(&records) != nil {
				return errors.New("invalid image manifest")
			}
		case id, id + ".json", "blobs/sha256/" + id:
			raw, e := io.ReadAll(io.LimitReader(t, 4<<20))
			var cfg struct{ OS, Architecture string }
			if e != nil || found || artifact.Sum(raw) != id || json.Unmarshal(raw, &cfg) != nil || cfg.OS != "linux" || cfg.Architecture != arch {
				return errors.New("image config digest or platform mismatch")
			}
			found = true
		}
	}
	if !found || len(records) != 1 || len(records[0].RepoTags) != 1 || records[0].RepoTags[0] != tag {
		return errors.New("image absent or tag mismatch")
	}
	switch records[0].Config {
	case id, id + ".json", "blobs/sha256/" + id:
		return nil
	}
	return errors.New("unexpected image config")
}
