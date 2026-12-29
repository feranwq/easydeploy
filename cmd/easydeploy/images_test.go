package main

import (
	"archive/tar"
	"bytes"
	"easydeploy/internal/artifact"
	"fmt"
	"runtime"
	"testing"
)

func TestImageLock(t *testing.T) {
	data := []byte(fmt.Sprintf(`{"os":"linux","architecture":"%s"}`, runtime.GOARCH))
	id := artifact.Sum(data)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for path, b := range map[string][]byte{id: data, "manifest.json": []byte(fmt.Sprintf(`[{"Config":"%s","RepoTags":["test:v1"]}]`, id))} {
		if e := tw.WriteHeader(&tar.Header{Name: path, Size: int64(len(b))}); e != nil {
			t.Fatal(e)
		}
		if _, e := tw.Write(b); e != nil {
			t.Fatal(e)
		}
	}
	if e := tw.Close(); e != nil {
		t.Fatal(e)
	}
	for _, img := range []lockedImage{{"", "test:v1", "sha256:" + id}, {"", "other", "sha256:" + id}, {"", "test:v1", "sha256:bad"}} {
		e := checkArchive(bytes.NewReader(buf.Bytes()), img)
		if (e == nil) != (img.tag == "test:v1" && img.id == "sha256:"+id) {
			t.Fatal(img, e)
		}
	}
}
