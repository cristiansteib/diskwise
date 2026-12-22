// Package update replaces the running program with the latest release.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const releases = "https://github.com/cristiansteib/diskwise/releases"

// maxSize protects against a broken server; a release is about 4 MB.
const maxSize = 100 << 20

// Updater looks for and installs releases.
type Updater struct {
	Base    string // address of the releases page
	Current string // version of this program, without "v"
	Exe     string // the file to replace
}

// New prepares an update of the running program.
func New(current string) (*Updater, error) {
	u := &Updater{Base: releases, Current: current}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return u, err
	}
	_ = os.Remove(exe + ".old") // left by an update on Windows
	u.Exe = exe
	return u, nil
}

// Off reports whether this program does not look for updates.
func (u *Updater) Off() bool { return !u.Released() || os.Getenv(skipEnv) != "" }

// Released reports whether this program is a release, not a local build.
func (u *Updater) Released() bool { return semver.IsValid("v" + u.Current) }

// Managed reports whether mise installed the program, and so must update it.
func (u *Updater) Managed() bool {
	return strings.Contains(filepath.ToSlash(u.Exe), "/mise/installs/")
}

// Latest returns the newest version, or "" when this one is up to date.
func (u *Updater) Latest(ctx context.Context) (string, error) {
	// The page of the latest release redirects to its tag. Unlike the API,
	// it has no limit for users without a login.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// GitHub may answer from a cache that still holds an older release, also
	// with "no-cache". An address that nobody asked before is not in it.
	address := fmt.Sprintf("%s/latest?t=%d", u.Base, time.Now().UnixNano())
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "*/*")
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	_ = res.Body.Close()
	to, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		return "", err
	}
	tag := path.Base(to.Path)
	if !semver.IsValid(tag) {
		return "", fmt.Errorf("no release found (%s)", res.Status)
	}
	if semver.Compare(tag, "v"+u.Current) <= 0 {
		return "", nil
	}
	return strings.TrimPrefix(tag, "v"), nil
}

// Install downloads a version, checks it and puts it in place. progress gets
// the share that is downloaded, from 0 to 1.
func (u *Updater) Install(ctx context.Context, version string, progress func(float64)) error {
	if u.Exe == "" {
		return errors.New("cannot find the file of this program")
	}
	name, bin := fmt.Sprintf("diskwise_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH), "diskwise"
	if runtime.GOOS == "windows" {
		name, bin = fmt.Sprintf("diskwise_windows_%s.zip", runtime.GOARCH), "diskwise.exe"
	}
	from := u.Base + "/download/v" + version + "/"
	sums, err := get(ctx, from+"checksums.txt", nil)
	if err != nil {
		return err
	}
	data, err := get(ctx, from+name, progress)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if !strings.Contains("\n"+string(sums), "\n"+hex.EncodeToString(sum[:])+"  "+name+"\n") {
		return errors.New("the download is damaged (checksum)")
	}
	program, err := extract(data, name, bin)
	if err != nil {
		return err
	}
	return replace(u.Exe, program)
}

func get(ctx context.Context, address string, progress func(float64)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", address, res.Status)
	}
	var out bytes.Buffer
	body := io.LimitReader(res.Body, maxSize)
	for {
		_, err := io.CopyN(&out, body, 64<<10)
		if progress != nil && res.ContentLength > 0 {
			progress(float64(out.Len()) / float64(res.ContentLength))
		}
		if err == io.EOF {
			return out.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func extract(data []byte, name, bin string) ([]byte, error) {
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, err
		}
		f, err := z.Open(bin)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		return io.ReadAll(io.LimitReader(f, maxSize))
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	for t := tar.NewReader(z); ; {
		h, err := t.Next()
		if err != nil {
			return nil, fmt.Errorf("%s is not in the release: %w", bin, err)
		}
		if h.Name == bin {
			return io.ReadAll(io.LimitReader(t, maxSize))
		}
	}
}

// replace swaps the file in one step, so that a failure leaves the old one.
func replace(exe string, program []byte) error {
	f, err := os.CreateTemp(filepath.Dir(exe), ".diskwise-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(program)
	if err := errors.Join(err, f.Chmod(0o755), f.Close()); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(f.Name(), exe)
	}
	// Windows lets a running program be renamed, but not replaced.
	if err := os.Rename(exe, exe+".old"); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), exe); err != nil {
		return errors.Join(err, os.Rename(exe+".old", exe))
	}
	return nil
}

// checkTime is how long the start may wait for the answer about updates.
const checkTime = 2 * time.Second

// askTime is the same for an update that the user asked for.
const askTime = 20 * time.Second
