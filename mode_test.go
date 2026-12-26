package nfs_test

import (
	"os"
	"testing"
	"time"

	nfs "github.com/egdaemon/go-nfs"
	"github.com/egdaemon/go-nfs/helpers/memfs"
)

// modeinfo is a file of mode, which memfs can not hold with its setuid, setgid and sticky bits.
type modeinfo struct {
	mode os.FileMode
}

func (t modeinfo) Name() string       { return "file" }
func (t modeinfo) Size() int64        { return 0 }
func (t modeinfo) Mode() os.FileMode  { return t.mode }
func (t modeinfo) ModTime() time.Time { return time.Unix(0, 0) }
func (t modeinfo) IsDir() bool        { return t.mode.IsDir() }
func (t modeinfo) Sys() any           { return nil }

// chmods records the modes the server sets, without setting them.
type chmods struct {
	modes []os.FileMode
}

func (t *chmods) Chmod(name string, mode os.FileMode) error {
	t.modes = append(t.modes, mode)
	return nil
}

func (t *chmods) Lchown(name string, uid int, gid int) error { return nil }

func (t *chmods) Chown(name string, uid int, gid int) error { return nil }

func (t *chmods) Chtimes(name string, atime time.Time, mtime time.Time) error { return nil }

func TestToFileAttribute(t *testing.T) {
	check := func(t *testing.T, mode os.FileMode, want uint32) {
		if got := nfs.ToFileAttribute(modeinfo{mode: mode}, "/file").FileMode; got != want {
			t.Fatalf("mode %v is reported as %#o, want %#o", mode, got, want)
		}
	}

	t.Run("permission bits", func(t *testing.T) {
		check(t, 0o755, 0o755)
	})

	t.Run("setuid", func(t *testing.T) {
		check(t, os.ModeSetuid|0o755, 0o4755)
	})

	t.Run("setgid directory", func(t *testing.T) {
		check(t, os.ModeDir|os.ModeSetgid|0o775, 0o2775)
	})

	t.Run("sticky directory", func(t *testing.T) {
		check(t, os.ModeDir|os.ModeSticky|0o777, 0o1777)
	})

	t.Run("type bits are left to the type", func(t *testing.T) {
		attr := nfs.ToFileAttribute(modeinfo{mode: os.ModeSymlink | 0o777}, "/file")
		if attr.FileMode != 0o777 || attr.Type != nfs.FileTypeLink {
			t.Fatalf("symlink is reported as %#o of type %v", attr.FileMode, attr.Type)
		}
	})
}

func TestFileAttributeMode(t *testing.T) {
	check := func(t *testing.T, mode os.FileMode) {
		if got := nfs.ToFileAttribute(modeinfo{mode: mode}, "/file").Mode(); got != mode {
			t.Fatalf("mode %v reads back as %v", mode, got)
		}
	}

	t.Run("setuid file", func(t *testing.T) {
		check(t, os.ModeSetuid|0o755)
	})

	t.Run("setgid file", func(t *testing.T) {
		check(t, os.ModeSetgid|0o755)
	})

	t.Run("sticky directory", func(t *testing.T) {
		check(t, os.ModeDir|os.ModeSticky|0o777)
	})

	t.Run("symlink", func(t *testing.T) {
		check(t, os.ModeSymlink|0o777)
	})

	t.Run("character device", func(t *testing.T) {
		check(t, os.ModeDevice|os.ModeCharDevice|0o666)
	})

	t.Run("named pipe", func(t *testing.T) {
		check(t, os.ModeNamedPipe|0o644)
	})
}

func TestSetFileAttributesMode(t *testing.T) {
	t.Run("special bits", func(t *testing.T) {
		mode := uint32(0o6755)
		if got := (&nfs.SetFileAttributes{SetMode: &mode}).Mode(0o644); got != os.ModeSetuid|os.ModeSetgid|0o755 {
			t.Fatalf("mode %#o is %v", mode, got)
		}
	})

	t.Run("sticky bit", func(t *testing.T) {
		mode := uint32(0o1777)
		if got := (&nfs.SetFileAttributes{SetMode: &mode}).Mode(0o644); got != os.ModeSticky|0o777 {
			t.Fatalf("mode %#o is %v", mode, got)
		}
	})

	t.Run("default", func(t *testing.T) {
		if got := (&nfs.SetFileAttributes{}).Mode(0o644); got != 0o644 {
			t.Fatalf("an unset mode is %v", got)
		}
	})
}

func TestSetFileAttributesApply(t *testing.T) {
	apply := func(t *testing.T, mode uint32) []os.FileMode {
		var (
			fsys    = memfs.New()
			changes = &chmods{}
		)

		f, err := fsys.OpenFile("/file", os.O_CREATE|os.O_WRONLY, 0o755)
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}

		if err = (&nfs.SetFileAttributes{SetMode: &mode}).Apply(changes, fsys, "/file"); err != nil {
			t.Fatal(err)
		}

		return changes.modes
	}

	t.Run("setuid reaches chmod", func(t *testing.T) {
		if modes := apply(t, 0o4755); len(modes) != 1 || modes[0] != os.ModeSetuid|0o755 {
			t.Fatalf("chmod u+s set %v", modes)
		}
	})

	t.Run("unchanged mode is not set", func(t *testing.T) {
		if modes := apply(t, 0o755); len(modes) != 0 {
			t.Fatalf("an unchanged mode set %v", modes)
		}
	})
}
