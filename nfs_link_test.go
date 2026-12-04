package nfs_test

import (
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	nfs "github.com/egdaemon/go-nfs"
	"github.com/egdaemon/go-nfs/helpers"
	"github.com/egdaemon/go-nfs/helpers/memfs"
	"github.com/go-git/go-billy/v5"
	nfsc "github.com/willscott/go-nfs-client/nfs"
	rpc "github.com/willscott/go-nfs-client/nfs/rpc"
	"github.com/willscott/go-nfs-client/nfs/xdr"
)

type hardlink struct {
	path string
	link string
}

// linkingFS records the links the server makes, which memfs can not hold.
type linkingFS struct {
	billy.Filesystem
	m     sync.Mutex
	links []hardlink
}

func (t *linkingFS) Link(path string, link string) error {
	t.m.Lock()
	defer t.m.Unlock()
	t.links = append(t.links, hardlink{path: path, link: link})
	return nil
}

func (t *linkingFS) linked(want hardlink) bool {
	t.m.Lock()
	defer t.m.Unlock()
	return slices.Contains(t.links, want)
}

func (t *linkingFS) Mknod(path string, mode uint32, major uint32, minor uint32) error {
	return os.ErrPermission
}

func (t *linkingFS) Mkfifo(path string, mode uint32) error {
	return os.ErrPermission
}

func (t *linkingFS) Socket(path string) error {
	return os.ErrPermission
}

func (t *linkingFS) Chmod(name string, mode os.FileMode) error {
	return nil
}

func (t *linkingFS) Lchown(name string, uid int, gid int) error {
	return nil
}

func (t *linkingFS) Chown(name string, uid int, gid int) error {
	return nil
}

func (t *linkingFS) Chtimes(name string, atime time.Time, mtime time.Time) error {
	return nil
}

// link calls LINK with LINK3args, giving the file the name in the directory, and returns its status and
// the rest of its reply.
func link(t *testing.T, target *nfsc.Target, file []byte, dir []byte, name string) (status uint32, rest []byte) {
	type args struct {
		rpc.Header
		File []byte
		Dir  []byte
		Name string
	}

	res, err := target.Call(&args{
		Header: rpc.Header{
			Rpcvers: 2,
			Vers:    nfsc.Nfs3Vers,
			Prog:    nfsc.Nfs3Prog,
			Proc:    uint32(nfs.NFSProcedureLink),
			Cred:    rpc.AuthNull,
			Verf:    rpc.AuthNull,
		},
		File: file,
		Dir:  dir,
		Name: name,
	})
	if err != nil {
		t.Fatal(err)
	}
	if status, err = xdr.ReadUint32(res); err != nil {
		t.Fatal(err)
	}
	if rest, err = io.ReadAll(res); err != nil {
		t.Fatal(err)
	}
	return status, rest
}

func TestLink(t *testing.T) {
	var (
		fsys     = &linkingFS{Filesystem: memfs.New()}
		f        billy.File
		listener net.Listener
		c        *rpc.Client
		target   *nfsc.Target
		file     []byte
		dir      []byte
		err      error
	)

	for _, name := range []string{"/file", "/taken"} {
		if f, err = fsys.Create(name); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if listener, err = net.Listen("tcp", "localhost:0"); err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		_ = nfs.Serve(listener, helpers.NewCachingHandler(helpers.NewNullAuthHandler(fsys), 1024))
	}()

	if c, err = rpc.DialTCP(listener.Addr().Network(), listener.Addr().String(), false); err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	mounter := &nfsc.Mount{Client: c}
	if target, err = mounter.Mount("/", rpc.AuthNull); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mounter.Unmount() }()

	if _, file, err = target.Lookup("/file"); err != nil {
		t.Fatal(err)
	}
	if _, dir, err = target.Lookup("/"); err != nil {
		t.Fatal(err)
	}

	t.Run("links a new name to the file", func(t *testing.T) {
		status, rest := link(t, target, file, dir, "hard")
		if status != uint32(nfs.NFSStatusOk) {
			t.Fatal(nfsc.NFS3Error(status))
		}
		if !fsys.linked(hardlink{path: "file", link: "hard"}) {
			t.Fatalf("hard is not linked to file: %v", fsys.links)
		}
		if len(rest) < 4 || rest[3] != 1 {
			t.Fatal("LINK3resok has no file attributes")
		}
	})

	t.Run("refuses a name that exists", func(t *testing.T) {
		status, rest := link(t, target, file, dir, "taken")
		if status != uint32(nfs.NFSStatusExist) {
			t.Fatalf("status %d, want %d", status, nfs.NFSStatusExist)
		}
		if fsys.linked(hardlink{path: "file", link: "taken"}) {
			t.Fatal("taken was linked")
		}
		if len(rest) != 12 {
			t.Fatalf("LINK3resfail is %d bytes, want 12", len(rest))
		}
	})
}
