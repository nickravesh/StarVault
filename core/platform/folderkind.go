package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// FolderKind says whether a folder is a poor place for a vault: synced by a
// cloud client, which can damage git folders, or on a network drive (system
// design §5.2).
type FolderKind struct {
	// Kind is "" for an ordinary folder, "cloud" or "network".
	Kind string `json:"kind"`
	// Name is the sync client, for a cloud folder: "iCloud Drive".
	Name string `json:"name"`
}

// KindOf recognises the folders of known sync clients by path, and network
// drives by their filesystem. A folder it misses only means no warning. The
// folder needn't exist yet.
func KindOf(path string) FolderKind {
	home, _ := os.UserHomeDir()
	paths := []string{filepath.Clean(path)}
	// The folder a link leads to counts too.
	at := nearest(path)
	if real, err := filepath.EvalSymlinks(at); err == nil && real != at {
		rest, _ := filepath.Rel(at, filepath.Clean(path))
		paths = append(paths, filepath.Join(real, rest))
	}
	for _, p := range paths {
		if name := cloudName(p, home, runtime.GOOS, os.Getenv); name != "" {
			return FolderKind{Kind: "cloud", Name: name}
		}
	}
	if isNetwork(at) {
		return FolderKind{Kind: "network"}
	}
	return FolderKind{}
}

// nearest is the closest folder to path that exists.
func nearest(path string) string {
	p := filepath.Clean(path)
	for {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(p)
		if parent == p {
			return p
		}
		p = parent
	}
}

// cloudName is the sync client whose folder p is in, or "".
func cloudName(p, home, goos string, env func(string) string) string {
	in := func(dir string) bool { return dir != "" && within(p, dir, goos != "linux") }
	at := func(parts ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, parts...)...)
	}
	switch goos {
	case "darwin":
		mobile := at("Library", "Mobile Documents")
		if in(mobile) {
			return "iCloud Drive"
		}
		// "Desktop & Documents Folders" in iCloud leaves a link to each in
		// iCloud Drive.
		for _, d := range []string{"Desktop", "Documents"} {
			if in(at(d)) {
				if _, err := os.Lstat(filepath.Join(mobile, "com~apple~CloudDocs", d)); err == nil {
					return "iCloud Drive"
				}
			}
		}
		if storage := at("Library", "CloudStorage"); in(storage) {
			rel, _ := filepath.Rel(storage, p)
			first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			client, _, _ := strings.Cut(first, "-") // OneDrive-Personal, GoogleDrive-maya@…
			switch {
			case strings.HasPrefix(client, "GoogleDrive"):
				return "Google Drive"
			case client == "" || client == ".":
				return "a cloud drive"
			}
			return client
		}
	case "windows":
		for _, v := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
			if in(env(v)) {
				return "OneDrive"
			}
		}
		if in(at("iCloudDrive")) {
			return "iCloud Drive"
		}
	}
	for _, dir := range append(dropboxDirs(home, goos, env), at("Dropbox")) {
		if in(dir) {
			return "Dropbox"
		}
	}
	if in(at("Google Drive")) {
		return "Google Drive"
	}
	return ""
}

// dropboxDirs reads where Dropbox keeps its folders, from the file it
// writes for other apps to find them.
func dropboxDirs(home, goos string, env func(string) string) []string {
	var files []string
	if goos != "windows" && home != "" {
		files = []string{filepath.Join(home, ".dropbox", "info.json")}
	}
	if goos == "windows" {
		for _, v := range []string{"APPDATA", "LOCALAPPDATA"} {
			if d := env(v); d != "" {
				files = append(files, filepath.Join(d, "Dropbox", "info.json"))
			}
		}
	}
	var dirs []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var accounts map[string]struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(b, &accounts) != nil {
			continue
		}
		for _, a := range accounts {
			if a.Path != "" {
				dirs = append(dirs, filepath.Clean(a.Path))
			}
		}
	}
	return dirs
}

// within reports whether p is dir or inside it; fold ignores case, as most
// macOS and Windows disks do.
func within(p, dir string, fold bool) bool {
	p, dir = filepath.Clean(p), filepath.Clean(dir)
	if fold {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// networkFS are the filesystems of network drives, as Linux names them.
var networkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "ncpfs": true, "afs": true, "ceph": true, "davfs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "fuse.davfs2": true, "fuse.glusterfs": true, "fuse.s3fs": true, "fuse.gvfsd-fuse": true,
}

// networkMount reports whether p is on a network drive, from the text of
// /proc/self/mountinfo: the mount with the longest matching path decides,
// the later one if two match equally.
func networkMount(mountinfo, p string) bool {
	best, network := -1, false
	for _, line := range strings.Split(mountinfo, "\n") {
		// 36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 - ext3 /dev/root rw
		before, after, ok := strings.Cut(line, " - ")
		f := strings.Fields(before)
		if !ok || len(f) < 5 {
			continue
		}
		mount := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[4])
		if len(mount) < best || !(mount == "/" || p == mount || strings.HasPrefix(p, mount+"/")) {
			continue
		}
		fs, _, _ := strings.Cut(after, " ")
		best, network = len(mount), networkFS[fs]
	}
	return network
}
