package addonpkg

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	plugintemplates "github.com/qnlbnsl/lgtm-studio/third_party/lgtm-studio-plugins"
)

const (
	MaxFiles = 2000
	MaxBytes = 50 << 20
)

var errFolder = errors.New("choose an accessible absolute folder without symbolic links")

// CheckPath also applies to Git archive entries, before any data is read.
func CheckPath(name string) error {
	if !fs.ValidPath(name) || name == "." || len(name) > 4096 || strings.Count(name, "/") > 64 || strings.ContainsAny(name, "\\:\x00") {
		return errors.New("the package contains an unsafe path")
	}
	return nil
}

func open(ctx context.Context, folder string, create bool) (*os.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(folder) || folder != filepath.Clean(folder) {
		return nil, errFolder
	}
	if create {
		if err := os.Mkdir(folder, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, errFolder
		}
	}
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() {
		return nil, errFolder
	}
	r, err := os.OpenRoot(folder)
	if err != nil {
		return nil, errFolder
	}
	now, err := r.Stat(".")
	if err != nil || !os.SameFile(info, now) {
		r.Close()
		return nil, errFolder
	}
	return r, nil
}

// Walk in small batches. fs.WalkDir would read a whole untrusted folder before
// enforcing the entry budget. Only addon.json is needed by the client.
func LoadFolderBytes(ctx context.Context, folder string) ([]byte, error) {
	r, err := open(ctx, folder, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var size int64
	var files int
	var manifest fs.FileInfo
	seen := map[string]bool{}
	var walk func(string) error
	walk = func(dir string) error {
		f, err := r.OpenFile(filepath.FromSlash(dir), os.O_RDONLY|platform.Directory|platform.Nonblock, 0)
		if err != nil {
			return errFolder
		}
		defer f.Close()
		for {
			entries, e := f.ReadDir(64)
			for _, ent := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				name := ent.Name()
				if dir != "." {
					name = dir + "/" + name
				}
				if err := CheckPath(name); err != nil {
					return err
				}
				info, err := r.Lstat(filepath.FromSlash(name))
				if err != nil {
					return errFolder
				}
				if name == ".git" && info.IsDir() {
					continue
				}
				key := strings.ToLower(name)
				if seen[key] {
					return errors.New("package paths differ only by case")
				}
				seen[key] = true
				if len(seen) > MaxFiles*2 {
					return errors.New("too many entries in the package")
				}
				switch {
				case info.IsDir():
					if err = walk(name); err != nil {
						return err
					}
				case info.Mode().IsRegular():
					files++
					if files > MaxFiles || info.Size() > MaxBytes-size {
						return errors.New("the package exceeds 2,000 files or 50 MiB")
					}
					size += info.Size()
					if name == "addon.json" {
						manifest = info
					}
				default:
					return errors.New("package entries must be ordinary files or directories without symbolic links")
				}
			}
			if e == io.EOF {
				return nil
			}
			if e != nil {
				return errFolder
			}
		}
	}
	if err = walk("."); err != nil {
		return nil, err
	}
	if manifest == nil {
		return nil, errors.New("the folder must contain addon.json")
	}
	file, err := r.OpenFile("addon.json", os.O_RDONLY|platform.Nonblock, 0)
	if err != nil {
		return nil, errFolder
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(manifest, actual) {
		return nil, errFolder
	}
	raw, err := io.ReadAll(io.LimitReader(file, MaxManifest+1))
	if err != nil {
		return nil, errFolder
	}
	if _, err = Parse(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func LoadFolder(ctx context.Context, folder string) (*webv1.Manifest, error) {
	raw, err := LoadFolderBytes(ctx, folder)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

var separators = regexp.MustCompile(`[^a-z0-9]+`)

func starter(kind, name string) (fs.FS, []byte, error) {
	if kind != "widget" && kind != "dashboard" {
		return nil, nil, errors.New("choose a widget or dashboard template")
	}
	source, err := fs.Sub(plugintemplates.Files, "templates/"+kind)
	if err != nil {
		return nil, nil, err
	}
	raw, err := fs.ReadFile(source, "addon.json")
	if err != nil {
		return nil, nil, err
	}
	var doc object
	if err = json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, err
	}
	name = strings.TrimSpace(name)
	id := strings.Trim(separators.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(id) < 3 || !PublicID(id) {
		id = kind + "-" + id
	}
	if len(id) > 48 {
		id = strings.TrimRight(id[:48], "-")
	}
	id = strings.TrimRight(id, "-")
	doc["name"], doc["id"], doc["by"] = name, id, "You"
	group, max := "widgets", 32
	if kind == "dashboard" {
		group, max = "centers", 24
	}
	if utf8.RuneCountInString(name) > max {
		name = string([]rune(name)[:max])
	}
	doc["provides"].(object)[group].([]any)[0].(object)["name"] = name
	raw, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	raw = append(raw, '\n')
	_, err = Parse(raw)
	return source, raw, err
}

func CreateTemplateBytes(ctx context.Context, folder, kind, name string) ([]byte, error) {
	source, raw, err := starter(kind, name)
	if err != nil {
		return nil, err
	}
	r, err := open(ctx, folder, true)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(".")
	if err != nil {
		return nil, errFolder
	}
	_, err = f.ReadDir(1)
	f.Close()
	if err != io.EOF {
		return nil, errors.New("choose an empty folder for the template")
	}
	err = fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		dst := filepath.FromSlash(path)
		if entry.IsDir() {
			return r.Mkdir(dst, 0700)
		}
		data := raw
		if path != "addon.json" {
			if data, err = fs.ReadFile(source, path); err != nil {
				return err
			}
		}
		file, err := r.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, werr := file.Write(data)
		return errors.Join(werr, file.Close())
	})
	if err != nil {
		return nil, errors.New("the template files could not be written to this folder")
	}
	return raw, nil
}

func CreateTemplate(ctx context.Context, folder, kind, name string) (*webv1.Manifest, error) {
	raw, err := CreateTemplateBytes(ctx, folder, kind, name)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}
