package lsmod

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lsmod and compares the answers with lsmod of
// kmod.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lsmod)
}

// TestModules lists a /proc/modules in memory. The want is what lsmod of
// kmod 34.4 wrote for the same modules.
func TestModules(t *testing.T) {
	const modules = "vhost_net 36864 0 - Live 0x0000000000000000\n" +
		"tap 36864 1 vhost_net, Live 0x0000000000000000\n" +
		"vmw_vsock_virtio_transport_common 61440 1 vhost_vsock, Live 0x0000000000000000\n" +
		"nf_nat 61440 3 nft_masq,nft_chain_nat,xt_MASQUERADE, Live 0x0000000000000000\n"
	const want = "Module                  Size  Used by\n" +
		"vhost_net              36864  0\n" +
		"tap                    36864  1 vhost_net\n" +
		"vmw_vsock_virtio_transport_common    61440  1 vhost_vsock\n" +
		"nf_nat                 61440  3 nft_masq,nft_chain_nat,xt_MASQUERADE\n"
	mem := vfs.NewMem()
	if err := mem.Mkdir("proc", 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.OpenFile(mem, "proc/modules", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte(modules))
	f.Close()
	for _, args := range [][]string{nil, {"-s"}, {"--verbose"}} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"lsmod"}, args...), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			Host: applet.Host{Procs: &applet.FileProcs{FS: mem}},
		}
		st := Lsmod.Run(context.Background(), inv).Status
		if out.String() != want || st != 0 {
			t.Errorf("%v: got\n%s, %d; want\n%s", args, out.String(), st, want)
		}
	}
	var out bytes.Buffer
	inv := &applet.Invocation{Args: []string{"lsmod"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out}
	if st := Lsmod.Run(context.Background(), inv).Status; st != 1 || !strings.HasPrefix(out.String(), "lsmod: ERROR: ") {
		t.Errorf("without Procs: got %q, %d", out.String(), st)
	}
}
