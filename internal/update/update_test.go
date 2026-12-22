package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

const program = "the new program"

func archive(t *testing.T) (string, []byte) {
	t.Helper()
	var b bytes.Buffer
	if runtime.GOOS == "windows" {
		z := zip.NewWriter(&b)
		w, err := z.Create("diskwise.exe")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(program))
		_ = z.Close()
		return "diskwise_windows_" + runtime.GOARCH + ".zip", b.Bytes()
	}
	g := gzip.NewWriter(&b)
	w := tar.NewWriter(g)
	for name, s := range map[string]string{"README.md": "x", "diskwise": program} {
		_ = w.WriteHeader(&tar.Header{Name: name, Size: int64(len(s)), Mode: 0o755})
		_, _ = w.Write([]byte(s))
	}
	_ = w.Close()
	_ = g.Close()
	return fmt.Sprintf("diskwise_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH), b.Bytes()
}

func setup(t *testing.T, damaged bool) *Updater {
	t.Helper()
	name, data := archive(t)
	sum := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	if damaged {
		data = append(data, 0)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/tag/v1.10.0", http.StatusFound) })
	mux.HandleFunc("/download/v1.10.0/checksums.txt", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("00  other\n" + sum)) })
	mux.HandleFunc("/download/v1.10.0/"+name, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	exe := filepath.Join(t.TempDir(), "diskwise")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Updater{Base: srv.URL, Current: "1.9.0", Exe: exe}
}

func TestLatest(t *testing.T) {
	u := setup(t, false)
	for current, want := range map[string]string{"1.9.0": "1.10.0", "1.10.0": "", "2.0.0": ""} {
		u.Current = current
		if got, err := u.Latest(context.Background()); err != nil || got != want {
			t.Errorf("from %s: %q %v, want %q", current, got, err, want)
		}
	}
	if u.Current = "dev"; u.Released() {
		t.Error("a local build must not update itself")
	}
}

// A cache in front of the releases must not hide a new one.
func TestLatestIsNotCached(t *testing.T) {
	tag, cache := "v1.0.0", map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cache[r.URL.String()]; !ok {
			cache[r.URL.String()] = tag
		}
		http.Redirect(w, r, "/tag/"+cache[r.URL.String()], http.StatusFound)
	}))
	defer srv.Close()
	u := &Updater{Base: srv.URL, Current: "1.0.0"}
	if v, err := u.Latest(context.Background()); v != "" || err != nil {
		t.Fatal(v, err)
	}
	time.Sleep(20 * time.Millisecond) // the clock of Windows is coarse
	tag = "v1.1.0"
	if v, err := u.Latest(context.Background()); v != "1.1.0" || err != nil {
		t.Errorf("%q %v, want 1.1.0", v, err)
	}
}

func TestInstall(t *testing.T) {
	u := setup(t, false)
	var share float64
	if err := u.Install(context.Background(), "1.10.0", func(f float64) { share = f }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(u.Exe)
	fi, err := os.Stat(u.Exe)
	if err != nil || string(got) != program || share != 1 {
		t.Errorf("%v: file %q, progress %v", err, got, share)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Error(fi.Mode())
	}
}

func TestDamagedDownloadChangesNothing(t *testing.T) {
	u := setup(t, true)
	if err := u.Install(context.Background(), "1.10.0", nil); err == nil {
		t.Error("must fail")
	}
	if got, _ := os.ReadFile(u.Exe); string(got) != "old" {
		t.Errorf("file is now %q", got)
	}
	if e, _ := os.ReadDir(filepath.Dir(u.Exe)); len(e) != 1 {
		t.Error("left files behind")
	}
}
