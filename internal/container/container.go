// Package container reads and writes the files that hold a Live document:
// gzip-compressed XML (.als, .adv, .adg) or plain XML. Writes are atomic
// (temporary file in the same directory, fsync, rename), keep a timestamped
// backup, refuse to run while Live is open unless forced, and can refuse to
// overwrite a file that changed since it was read.
package container

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Origin guesses which program wrote a gzip stream, from its header.
type Origin string

const (
	OriginLive   Origin = "live"        // FLG=0, MTIME=0, OS=3 (Unix)
	OriginPython Origin = "python-gzip" // FNAME set, OS=255
	OriginOther  Origin = "other"
	OriginNoGzip Origin = "plain-xml"
	gzipMagic0          = 0x1f
	gzipMagic1          = 0x8b
)

// Info describes a file as it was read.
type Info struct {
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModTime    time.Time `json:"mod_time"`
	SHA256     string    `json:"sha256"`
	Compressed bool      `json:"compressed"`
	Origin     Origin    `json:"origin"`
	XMLSize    int       `json:"xml_size"`
}

// ErrLiveRunning is returned by Write when Live is running and Force is not set.
var ErrLiveRunning = errors.New("Live is running: close it first or pass --force (Live may overwrite the file when it saves)")

// ErrConflict is returned by Write when the file on disk no longer matches the
// hash it had when it was read.
var ErrConflict = errors.New("the file changed on disk since it was read")

// GzipOrigin classifies a gzip header.
func GzipOrigin(b []byte) Origin {
	if len(b) < 10 || b[0] != gzipMagic0 || b[1] != gzipMagic1 {
		return OriginNoGzip
	}
	flg, osb := b[3], b[9]
	mtime := uint32(b[4]) | uint32(b[5])<<8 | uint32(b[6])<<16 | uint32(b[7])<<24
	switch {
	case flg == 0 && osb == 3 && mtime == 0:
		return OriginLive
	case flg&8 != 0 && osb == 255:
		return OriginPython
	default:
		return OriginOther
	}
}

// Hash returns the hex SHA-256 of b.
func Hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Read loads a file and returns its XML bytes.
func Read(path string) ([]byte, Info, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, Info{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, Info{}, err
	}
	info := Info{Path: path, Size: st.Size(), ModTime: st.ModTime(), SHA256: Hash(raw), Origin: GzipOrigin(raw)}
	xml, err := Decode(raw)
	if err != nil {
		return nil, info, fmt.Errorf("%s: %w", path, err)
	}
	info.Compressed = info.Origin != OriginNoGzip
	info.XMLSize = len(xml)
	return xml, info, nil
}

// Decode returns the XML inside raw, decompressing it if it is gzip.
func Decode(raw []byte) ([]byte, error) {
	if len(raw) >= 2 && raw[0] == gzipMagic0 && raw[1] == gzipMagic1 {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return io.ReadAll(zr)
	}
	if bytes.HasPrefix(bytes.TrimLeft(raw, " \t\r\n"), []byte("<")) {
		return raw, nil
	}
	return nil, errors.New("neither gzip nor XML")
}

// Encode compresses XML the way Live does: no file name, zero mtime, OS=Unix.
// Level 6 keeps the header's XFL byte at 0, as in Live's own files.
func Encode(xml []byte) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(len(xml) / 6)
	zw, err := gzip.NewWriterLevel(&buf, 6)
	if err != nil {
		return nil, err
	}
	zw.Header.OS = 3
	if _, err := zw.Write(xml); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteOptions controls Write.
type WriteOptions struct {
	// Force writes even if Live is running.
	Force bool
	// NoBackup skips the timestamped backup of the existing file.
	NoBackup bool
	// BackupDir overrides the backup location
	// (default: <dir>/.alsctl/backups next to the file).
	BackupDir string
	// ExpectSHA256, when set, makes Write fail with ErrConflict unless the file
	// currently on disk has this hash (optimistic concurrency).
	ExpectSHA256 string
	// Plain writes uncompressed XML (for debugging).
	Plain bool
}

// Result reports what Write did.
type Result struct {
	Path   string `json:"path"`
	Backup string `json:"backup,omitempty"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// Write stores xml at path atomically.
func Write(path string, xml []byte, opt WriteOptions) (Result, error) {
	res := Result{Path: path}
	if !opt.Force {
		running, err := LiveRunning()
		if err != nil {
			return res, fmt.Errorf("checking whether Live is running: %w", err)
		}
		if running {
			return res, ErrLiveRunning
		}
	}
	data := xml
	if !opt.Plain {
		var err error
		if data, err = Encode(xml); err != nil {
			return res, err
		}
	}
	res.Bytes = len(data)
	res.SHA256 = Hash(data)

	dir := filepath.Dir(path)
	existing, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	if opt.ExpectSHA256 != "" {
		if !exists || Hash(existing) != opt.ExpectSHA256 {
			return res, ErrConflict
		}
	}
	mode := os.FileMode(0o644)
	if exists {
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
		if !opt.NoBackup {
			bdir := opt.BackupDir
			if bdir == "" {
				bdir = filepath.Join(dir, ".alsctl", "backups")
			}
			if err := os.MkdirAll(bdir, 0o755); err != nil {
				return res, err
			}
			ext := filepath.Ext(path)
			base := strings.TrimSuffix(filepath.Base(path), ext)
			bpath := filepath.Join(bdir, fmt.Sprintf("%s.%s%s", base, time.Now().Format("20060102-150405.000"), ext))
			if err := writeFileSync(bpath, existing, mode); err != nil {
				return res, fmt.Errorf("backup: %w", err)
			}
			res.Backup = bpath
		}
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".alsctl-*")
	if err != nil {
		return res, err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return res, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return res, err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return res, err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		cleanup()
		return res, err
	}
	// Re-check right before the rename, to keep the race window small.
	if opt.ExpectSHA256 != "" {
		cur, err := os.ReadFile(path)
		if err != nil || Hash(cur) != opt.ExpectSHA256 {
			cleanup()
			return res, ErrConflict
		}
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return res, err
	}
	syncDir(dir)
	return res, nil
}

func writeFileSync(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// liveRunningHook lets tests replace process detection.
var liveRunningHook func() (bool, error)

// LiveRunning reports whether a Live process is running on this machine.
// On macOS the process is named "Live"; on Windows "Ableton Live*.exe".
// On other systems it always reports false.
func LiveRunning() (bool, error) {
	if liveRunningHook != nil {
		return liveRunningHook()
	}
	switch runtime.GOOS {
	case "darwin":
		err := exec.Command("pgrep", "-x", "Live").Run()
		if err == nil {
			return true, nil
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
			return false, nil
		}
		return false, err
	case "windows":
		out, err := exec.Command("tasklist", "/FO", "CSV", "/NH").Output()
		if err != nil {
			return false, err
		}
		return bytes.Contains(bytes.ToLower(out), []byte("ableton live")), nil
	default:
		return false, nil
	}
}
