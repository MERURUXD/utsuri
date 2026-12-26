package library

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSamples(t *testing.T) {
	const b = 64 << 10
	path := filepath.Join(t.TempDir(), "sample")
	for _, size := range []int{1, b, b + 1, 3 * b, 5 * b} {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(i % 251)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		want := data
		if size > 3*b {
			want = append(append(data[:b:b], data[2*b:3*b]...), data[4*b:]...)
		}
		got, err := Fingerprint(t.Context(), path, int64(size))
		if err != nil || got != fmt.Sprintf("%x", sha256.Sum256(want)) {
			t.Fatalf("size %d: %s %v", size, got, err)
		}
	}
}
