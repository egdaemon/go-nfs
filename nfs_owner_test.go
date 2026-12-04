package nfs_test

import (
	"net"
	"os"
	"sync"
	"testing"
	"time"

	nfs "github.com/egdaemon/go-nfs"
	"github.com/egdaemon/go-nfs/helpers"
	"github.com/egdaemon/go-nfs/helpers/memfs"
	"github.com/go-git/go-billy/v5"
	nfsc "github.com/willscott/go-nfs-client/nfs"
	rpc "github.com/willscott/go-nfs-client/nfs/rpc"
)

type owner struct {
	uid int
	gid int
}

// owningFS records the owners the server gives its files, which memfs can not hold.
type owningFS struct {
	billy.Filesystem
	m      sync.Mutex
	owners map[string]owner
}

func (t *owningFS) Lchown(name string, uid int, gid int) error {
	t.m.Lock()
	defer t.m.Unlock()
	t.owners[name] = owner{uid: uid, gid: gid}
	return nil
}

func (t *owningFS) Chown(name string, uid int, gid int) error {
	return t.Lchown(name, uid, gid)
}

func (t *owningFS) Chmod(name string, mode os.FileMode) error {
	return nil
}

func (t *owningFS) Chtimes(name string, atime time.Time, mtime time.Time) error {
	return nil
}

func (t *owningFS) owner(name string) (owner, bool) {
	t.m.Lock()
	defer t.m.Unlock()
	o, ok := t.owners[name]
	return o, ok
}

func TestCallerOwns(t *testing.T) {
	serve := func(t *testing.T, auth rpc.Auth) (*nfsc.Target, *owningFS) {
		var (
			fsys = &owningFS{Filesystem: memfs.New(), owners: map[string]owner{}}
		)

		// memfs acknowledges its root once it holds a file.
		f, err := fsys.Create("/root")
		if err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}

		listener, err := net.Listen("tcp", "localhost:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = listener.Close() })
		go func() {
			_ = nfs.Serve(listener, helpers.NewCachingHandler(helpers.NewNullAuthHandler(fsys), 1024))
		}()

		c, err := rpc.DialTCP(listener.Addr().Network(), listener.Addr().String(), false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)

		mounter := &nfsc.Mount{Client: c}
		target, err := mounter.Mount("/", auth)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = mounter.Unmount() })
		return target, fsys
	}

	owned := func(t *testing.T, fsys *owningFS, name string, want owner) {
		got, ok := fsys.owner(name)
		if !ok {
			t.Fatalf("%s was given no owner", name)
		}
		if got != want {
			t.Fatalf("%s is owned by %v, want %v", name, got, want)
		}
	}

	t.Run("gives a created file to the caller", func(t *testing.T) {
		target, fsys := serve(t, rpc.NewAuthUnix("machine", 1000, 1001).Auth())
		if _, err := target.Create("/file", 0644); err != nil {
			t.Fatal(err)
		}
		owned(t, fsys, "file", owner{uid: 1000, gid: 1001})
	})

	t.Run("gives a created directory to the caller", func(t *testing.T) {
		target, fsys := serve(t, rpc.NewAuthUnix("machine", 1000, 1001).Auth())
		if _, err := target.Mkdir("/dir", 0755); err != nil {
			t.Fatal(err)
		}
		owned(t, fsys, "dir", owner{uid: 1000, gid: 1001})
	})

	t.Run("gives a created symlink to the caller", func(t *testing.T) {
		target, fsys := serve(t, rpc.NewAuthUnix("machine", 1000, 1001).Auth())
		if err := target.Symlink("/root", "/link"); err != nil {
			t.Fatal(err)
		}
		owned(t, fsys, "link", owner{uid: 1000, gid: 1001})
	})

	t.Run("leaves a file the caller already owns", func(t *testing.T) {
		target, fsys := serve(t, rpc.NewAuthUnix("machine", 0, 0).Auth())
		if _, err := target.Create("/file", 0644); err != nil {
			t.Fatal(err)
		}
		if got, ok := fsys.owner("file"); ok {
			t.Fatalf("file was changed to %v", got)
		}
	})

	t.Run("leaves a file of a caller without credentials", func(t *testing.T) {
		target, fsys := serve(t, rpc.AuthNull)
		if _, err := target.Create("/file", 0644); err != nil {
			t.Fatal(err)
		}
		if got, ok := fsys.owner("file"); ok {
			t.Fatalf("file was given %v", got)
		}
	})
}
