// Package bridge embeds the AlsctlBridge Remote Script and installs it into
// Live's User Library.
package bridge

import (
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

//go:embed AlsctlBridge/__init__.py AlsctlBridge/LICENSE-MIT AlsctlBridge/CHANGES.md
var files embed.FS

// Name is the folder name, which Live shows as the control surface name.
const Name = "AlsctlBridge"

// DefaultRemoteScriptsDir is Live's per-user Remote Scripts folder on macOS
// (Windows: Documents\Ableton\User Library\Remote Scripts).
func DefaultRemoteScriptsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	mac := filepath.Join(home, "Music", "Ableton", "User Library", "Remote Scripts")
	win := filepath.Join(home, "Documents", "Ableton", "User Library", "Remote Scripts")
	for _, p := range []string{mac, win} {
		if st, err := os.Stat(filepath.Dir(p)); err == nil && st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("no Ableton User Library found (looked in %s and %s); pass --dir", filepath.Dir(mac), filepath.Dir(win))
}

// InstallResult reports what Install did.
type InstallResult struct {
	Dir    string `json:"dir"`
	Backup string `json:"backup,omitempty"`
	Files  int    `json:"files"`
}

// Install writes the script into remoteScriptsDir/AlsctlBridge. An existing
// installation is moved to backupRoot (outside Remote Scripts, so Live does not
// list it as another control surface).
func Install(remoteScriptsDir, backupRoot string) (InstallResult, error) {
	dst := filepath.Join(remoteScriptsDir, Name)
	res := InstallResult{Dir: dst}
	if err := os.MkdirAll(remoteScriptsDir, 0o755); err != nil {
		return res, err
	}
	if _, err := os.Stat(dst); err == nil {
		if err := os.MkdirAll(backupRoot, 0o755); err != nil {
			return res, err
		}
		res.Backup = filepath.Join(backupRoot, Name+"."+time.Now().Format("20060102-150405"))
		if err := os.Rename(dst, res.Backup); err != nil {
			return res, fmt.Errorf("backing up the existing script: %w", err)
		}
	}
	tmp, err := os.MkdirTemp(remoteScriptsDir, "."+Name+"-*")
	if err != nil {
		return res, err
	}
	err = fs.WalkDir(files, Name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		res.Files++
		return os.WriteFile(filepath.Join(tmp, filepath.Base(p)), b, 0o644)
	})
	if err == nil {
		err = os.Chmod(tmp, 0o755)
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.RemoveAll(tmp)
		return res, err
	}
	return res, nil
}

// Source returns the embedded __init__.py.
func Source() []byte {
	b, _ := files.ReadFile(Name + "/__init__.py")
	return b
}
