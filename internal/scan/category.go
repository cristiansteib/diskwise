package scan

import (
	"path/filepath"
	"strings"
)

// Category groups files by what they are for.
type Category int

const (
	CatDev Category = iota
	CatVM
	CatCache
	CatApps
	CatCode
	CatMedia
	CatData
	CatSystem
	CatOther
	NumCats
)

var catNames = [NumCats]string{
	"Dependencies & builds", "VMs, containers & AI models", "Caches, logs & temp", "Applications",
	"Code & documents", "Media", "Archives & databases", "System", "Other",
}

func (c Category) String() string { return catNames[c] }

var dirNames = map[string]Category{
	"node_modules": CatDev, "target": CatDev, ".venv": CatDev, "venv": CatDev, "Pods": CatDev,
	"DerivedData": CatDev, ".cargo": CatDev, ".rustup": CatDev, ".nvm": CatDev, ".gradle": CatDev,
	".m2": CatDev, ".next": CatDev, "CoreSimulator": CatDev, "go-build": CatDev, ".npm": CatDev,
	"mise": CatDev, "homebrew": CatDev, ".git": CatCode,
	"scoop": CatDev, ".nuget": CatDev, "npm-cache": CatDev, "wsl": CatVM, "Temp": CatCache, "INetCache": CatCache,
	".cache": CatCache, "Caches": CatCache, "Cache": CatCache, "Logs": CatCache, ".Trash": CatCache,
	"CachedData": CatCache, "Code Cache": CatCache, "GPUCache": CatCache,
	"com.docker.docker": CatVM, ".colima": CatVM, ".lima": CatVM, ".minikube": CatVM, ".ollama": CatVM,
	"vm_bundles": CatVM, "huggingface": CatVM,
}

var dirPaths = map[string]Category{
	"/System": CatSystem, "/usr": CatSystem, "/bin": CatSystem, "/sbin": CatSystem, "/lib": CatSystem,
	"/private": CatSystem, "/boot": CatSystem, "/Library": CatSystem, "/etc": CatSystem,
	"/Applications": CatApps, "/var/lib/docker": CatVM, "/var/cache": CatCache, "/var/log": CatCache,
	"/private/var/log": CatCache, "/private/tmp": CatCache, "/tmp": CatCache, "/private/var/folders": CatCache, "/Library/Developer": CatDev,
	"/usr/local": CatOther,
	"/Windows":   CatSystem, "/Program Files": CatApps, "/Program Files (x86)": CatApps, "/ProgramData": CatApps,
	"/Windows/Temp": CatCache, "/Windows.old": CatCache, "/$Recycle.Bin": CatCache, "/Recovery": CatSystem,
}

// dirCat gives the category that files in a directory inherit. Categories
// that describe a whole folder (dependencies, VMs, apps) stay in force below.
func dirCat(path, name string, parent Category) Category {
	if c, ok := dirPaths[pathKey(path)]; ok {
		return c
	}
	if c, ok := dirNames[name]; ok && (parent == CatOther || parent == CatCache || parent == CatCode) {
		return c
	}
	if parent == CatOther && strings.HasSuffix(name, ".app") {
		return CatApps
	}
	return parent
}

func pathKey(path string) string { return strings.TrimPrefix(filepath.ToSlash(path), "C:") }

func isDirPath(path string) bool {
	_, ok := dirPaths[pathKey(path)]
	return ok
}

// join is filepath.Join for a name from a folder listing.
func join(dir, name string) string {
	if strings.HasSuffix(dir, string(filepath.Separator)) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

func contextCat(path string) Category {
	path = filepath.ToSlash(path)
	cat, cur := CatOther, filepath.ToSlash(filepath.VolumeName(path))
	for _, part := range strings.Split(strings.Trim(path[len(cur):], "/"), "/") {
		cur += "/" + part
		cat = dirCat(cur, part, cat)
	}
	return cat
}

var extCats = func() map[string]Category {
	m := map[string]Category{}
	for c, list := range map[Category]string{
		CatMedia: "jpg jpeg png gif heic webp svg tiff psd raw mp4 mov mkv avi webm mp3 m4a wav flac aiff aac ogg blend stl 3mf",
		CatData:  "zip tar gz tgz xz zst bz2 7z rar dmg iso pkg deb rpm xip ipa apk aab db sqlite sqlite3 sql parquet csv wal",
		CatVM:    "qcow2 vmdk vdi vhd vhdx raw img gguf safetensors onnx pt",
		CatCode:  "go rs py js ts tsx jsx java kt swift c h cpp cs rb php sh lua dart html css json yaml yml toml xml md txt pdf doc docx xls xlsx ppt pptx key pages numbers pack ipynb jsonl",
		CatCache: "log tmp",
		CatDev:   "o a rlib rmeta class jar wasm pyc",
		CatApps:  "dylib so exe dll msi",
	} {
		for _, e := range strings.Fields(list) {
			m[e] = c
		}
	}
	m["raw"] = CatVM // disk images here are far larger than camera files
	return m
}()

func fileCat(name string, dir Category) Category {
	if dir != CatOther {
		return dir
	}
	if c, ok := extCats[extOf(name)]; ok {
		return c
	}
	return CatOther
}

func extOf(name string) string {
	e := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if e == "" || len(e) > 10 || strings.HasPrefix(name, ".") && strings.Count(name, ".") == 1 {
		return "(none)"
	}
	for _, r := range e {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return "(none)"
		}
	}
	if strings.Trim(e, "0123456789") == "" {
		return "(none)"
	}
	return e
}
