package fixtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

// Mini is a one-layer image served by the fixture registry for library/nginx:1.25.
type Mini struct {
	Manifest []byte
	Blobs    map[string][]byte
}

var nginxImage = buildMini()

// NginxImage is the one-layer image the fixture serves for library/nginx:1.25.
func NginxImage() Mini { return nginxImage }

func buildMini() Mini {
	var layer bytes.Buffer
	tw := tar.NewWriter(&layer)
	payload := []byte("hi\n")
	hdr := &tar.Header{Name: "hello", Mode: 0o644, Size: int64(len(payload)), ModTime: time.Unix(0, 0)}
	_ = tw.WriteHeader(hdr)
	_, _ = tw.Write(payload)
	_ = tw.Close()
	layerBytes := layer.Bytes()
	diff := sha256.Sum256(layerBytes)

	cfg, _ := json.Marshal(map[string]any{
		"architecture": "amd64",
		"os":           "linux",
		"config":       map[string]any{"Cmd": []string{"/bin/hello"}},
		"rootfs": map[string]any{
			"type":     "layers",
			"diff_ids": []string{"sha256:" + hex.EncodeToString(diff[:])},
		},
	})
	cfgSum := sha256.Sum256(cfg)

	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.NoCompression)
	zw.ModTime = time.Unix(0, 0)
	_, _ = zw.Write(layerBytes)
	_ = zw.Close()
	gzBytes := gz.Bytes()
	gzSum := sha256.Sum256(gzBytes)

	manifest, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.docker.distribution.manifest.v2+json",
		"config": map[string]any{
			"mediaType": "application/vnd.docker.container.image.v1+json",
			"size":      len(cfg),
			"digest":    "sha256:" + hex.EncodeToString(cfgSum[:]),
		},
		"layers": []any{map[string]any{
			"mediaType": "application/vnd.docker.image.rootfs.diff.tar.gzip",
			"size":      len(gzBytes),
			"digest":    "sha256:" + hex.EncodeToString(gzSum[:]),
		}},
	})
	return Mini{
		Manifest: manifest,
		Blobs: map[string][]byte{
			"sha256:" + hex.EncodeToString(cfgSum[:]): cfg,
			"sha256:" + hex.EncodeToString(gzSum[:]):  gzBytes,
		},
	}
}

// AssertImageTar checks that body is a docker-load tar of library/nginx:1.25 containing hello.
func AssertImageTar(t *testing.T, body []byte) {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(body))
	var manifest []byte
	var repos []byte
	hello := ""
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case hdr.Name == "manifest.json":
			manifest, _ = io.ReadAll(tr)
		case hdr.Name == "repositories":
			repos, _ = io.ReadAll(tr)
		case strings.HasSuffix(hdr.Name, "/layer.tar"):
			inner := tar.NewReader(tr)
			for {
				lh, err := inner.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if lh.Name == "hello" {
					b, _ := io.ReadAll(inner)
					hello = string(b)
				}
			}
		default:
			_, _ = io.Copy(io.Discard, tr)
		}
	}
	if !bytes.Contains(manifest, []byte(NginxRepo+":"+NginxTag)) {
		t.Fatalf("manifest = %s", manifest)
	}
	if !bytes.Contains(repos, []byte(NginxRepo)) || !bytes.Contains(repos, []byte(NginxTag)) {
		t.Fatalf("repositories = %s", repos)
	}
	if hello != "hi\n" {
		t.Fatalf("layer hello = %q", hello)
	}
}
