package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCloudName(t *testing.T) {
	home := t.TempDir()
	h := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	elsewhere := t.TempDir()
	env := func(k string) string {
		switch k {
		case "OneDrive":
			return h("OneDrive - Maya")
		case "APPDATA":
			return h("AppData")
		}
		return ""
	}
	// Dropbox says where its folder is.
	info, _ := json.Marshal(map[string]any{"personal": map[string]string{"path": filepath.Join(elsewhere, "Box of drops")}})
	for _, d := range []string{h(".dropbox"), h("AppData", "Dropbox")} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "info.json"), info, 0o644)
	}
	cases := []struct{ goos, path, want string }{
		{"darwin", h("StarVault"), ""},
		{"darwin", h("Library", "Mobile Documents", "com~apple~CloudDocs", "Vault"), "iCloud Drive"},
		{"darwin", h("library", "mobile documents", "com~apple~CloudDocs"), "iCloud Drive"},
		{"darwin", h("Library", "CloudStorage", "OneDrive-Personal", "Vault"), "OneDrive"},
		{"darwin", h("Library", "CloudStorage", "GoogleDrive-maya@example.com", "My Drive"), "Google Drive"},
		{"darwin", h("Library", "CloudStorage", "Box-Box"), "Box"},
		{"darwin", h("Documents", "StarVault"), ""},
		{"darwin", filepath.Join(elsewhere, "Box of drops", "v"), "Dropbox"},
		{"windows", h("OneDrive - Maya", "Vault"), "OneDrive"},
		{"windows", h("OneDrive - Maya and others"), ""},
		{"windows", h("iCloudDrive", "Vault"), "iCloud Drive"},
		{"windows", filepath.Join(elsewhere, "Box of drops"), "Dropbox"},
		{"linux", h("Dropbox", "Vault"), "Dropbox"},
		{"linux", h("dropbox", "Vault"), ""},
		{"linux", h("Dropbox2"), ""},
		{"linux", filepath.Join(elsewhere, "Box of drops", "v"), "Dropbox"},
	}
	for _, c := range cases {
		if got := cloudName(c.path, home, c.goos, env); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.goos, c.path, got, c.want)
		}
	}
	// "Desktop & Documents Folders" turned on in iCloud.
	os.MkdirAll(h("Library", "Mobile Documents", "com~apple~CloudDocs", "Documents"), 0o755)
	if got := cloudName(h("Documents", "StarVault"), home, "darwin", env); got != "iCloud Drive" {
		t.Errorf("Documents in iCloud: %q", got)
	}
}

func TestNetworkMount(t *testing.T) {
	const info = `22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
30 22 0:40 / /mnt/nas rw - cifs //nas/share rw
31 30 8:17 / /mnt/nas/usb rw - ext4 /dev/sdb1 rw
32 22 0:41 / /home/maya/my\040server rw - fuse.sshfs maya@host: rw
33 22 0:42 / /media/ntfs rw - fuseblk /dev/sdc1 rw
`
	for p, want := range map[string]bool{
		"/home/maya/StarVault": false, "/mnt/nas": true, "/mnt/nas/vault": true, "/mnt/nasty": false,
		"/mnt/nas/usb/vault": false, "/home/maya/my server/vault": true, "/media/ntfs/vault": false,
	} {
		if got := networkMount(info, p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

func TestKindOfLocalFolder(t *testing.T) {
	if k := KindOf(filepath.Join(t.TempDir(), "not", "there", "yet")); k != (FolderKind{}) {
		t.Errorf("a temporary folder: %+v", k)
	}
}
