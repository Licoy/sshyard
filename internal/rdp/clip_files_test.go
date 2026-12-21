package rdp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func clipTestFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func clipTestRequest(index, op, count uint32) []byte {
	p := make([]byte, 24)
	le := binary.LittleEndian
	le.PutUint32(p, 0x12345678)
	le.PutUint32(p[4:], index)
	le.PutUint32(p[8:], op)
	le.PutUint32(p[20:], count)
	return p
}

func clipTestCaps(flags byte) []byte {
	return rdpTestClipPDU(7, 0, []byte{1, 0, 0, 0, 1, 0, 12, 0, 2, 0, 0, 0, flags, 0, 0, 0})
}

func TestRDPClipboardSourceValidation(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "a:b", "a?", "a*", "a<", "a>", "a|",
		"\xff", "a\x00", "file\n", "file\u202e", "file ", "file.", "CON.txt", "nul .foo", "AUX",
		"COM1", "com¹.ext", "Lpt9.ext", "CONIN$", "conout$", strings.Repeat("😀", 128)} {
		if validClipboardName(name) {
			t.Errorf("accepted unsafe name %q", name)
		}
	}
	path := clipTestFile(t, "résumé.txt", nil)
	dup := clipTestFile(t, "RE\u0301SUME\u0301.txt", nil)
	bad := [][]string{nil, make([]string, MaxClipboardFiles+1), {path, dup}, {path, path}, {"relative"},
		{t.TempDir()}, {os.DevNull}, {`\\server\share\file.txt`}, {`\\.\NUL`}, {filepath.Join(t.TempDir(), "missing")}}
	if runtime.GOOS != "windows" {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		bad = append(bad, []string{link})
	}
	for i, paths := range bad {
		if _, err := clipboardSources(paths); !errors.Is(err, ErrFileClipboardSource) {
			t.Errorf("invalid source list %d: %v", i, err)
		}
	}
}

func testOfferedFiles(t *testing.T, paths ...string) (*virtualChannels, *[]rdpVCTestPacket) {
	t.Helper()
	sources, err := clipboardSources(paths)
	if err != nil {
		t.Fatal(err)
	}
	items, err := openClipboardFiles(sources)
	if err != nil {
		t.Fatal(err)
	}
	v, sent := testRDPVirtualChannels(nil)
	c := &activeConn{wake: make(chan struct{}, 1)}
	v.clipboard.wakeWriter = c.signal
	t.Cleanup(func() { v.clipboard.dropFiles(ErrFileClipboardUnavailable) })
	for _, p := range [][]byte{clipTestCaps(4), rdpTestClipPDU(1, 0, nil), rdpTestClipPDU(3, 1, nil)} {
		if err := v.receiveClipboard(p); err != nil {
			t.Fatal(err)
		}
	}
	v.clipboard.offerFiles(items, &FilePaste{})
	if err := v.announceClipboard(); err != nil {
		t.Fatal(err)
	}
	short := make([]byte, 36)
	short[0], short[1] = 1, 0xc0
	copy(short[4:], "FileGroupDescriptorW")
	if len(*sent) != 3 || !bytes.Equal((*sent)[0].body(), clipTestCaps(12)) ||
		!bytes.Equal((*sent)[2].body(), rdpTestClipPDU(2, 4, short)) {
		t.Fatalf("short format negotiation: %v", *sent)
	}
	if err := v.receiveClipboard(rdpTestClipPDU(3, 1, nil)); err != nil {
		t.Fatal(err)
	}
	*sent = nil
	return v, sent
}

func TestRDPClipboardDescriptorsAndFileRanges(t *testing.T) {
	data := bytes.Repeat([]byte("abcde"), 1000)
	path := clipTestFile(t, "文件😀.txt", data)
	empty := clipTestFile(t, "empty", nil)
	v, sent := testOfferedFiles(t, path, empty)
	if err := v.receiveClipboard(rdpTestClipPDU(4, 0, []byte{1, 0xc0, 0, 0})); err != nil {
		t.Fatal(err)
	}
	// Byte-exact descriptors, including all reserved fields, no local directory.
	want := make([]byte, 4+2*592)
	want[0] = 2
	for i, name := range []string{"文件😀.txt", "empty"} {
		d := want[4+i*592:]
		d[0], d[1], d[36] = 0x44, 0x40, 0x80
		copy(d[72:], ntlmUTF16(name))
	}
	binary.LittleEndian.PutUint32(want[4+68:], uint32(len(data)))
	if len(*sent) != 1 || !bytes.Equal((*sent)[0].body(), rdpTestClipPDU(5, 1, want)) {
		t.Fatalf("unexpected descriptors %v", *sent)
	}
	if runtime.GOOS != "windows" {
		if err := os.Rename(path, path+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, bytes.Repeat([]byte("Z"), len(data)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		index, op, count, offset uint32
		want                     []byte
	}{
		{0, 1, 8, 0, binary.LittleEndian.AppendUint64(nil, uint64(len(data)))},
		{1, 1, 8, 0, make([]byte, 8)},
		{1, 2, 30, 0, nil},
		{0, 2, 4096, 3, data[3:4099]},
		{0, 2, 4096, 4099, data[4099:]},
		{0, 2, 32, 5000, nil},
	} {
		*sent = nil
		p := clipTestRequest(tc.index, tc.op, tc.count)
		binary.LittleEndian.PutUint32(p[12:], tc.offset)
		if err := v.receiveClipboard(rdpTestClipPDU(8, 0, p)); err != nil {
			t.Fatal(err)
		}
		clipCheckFileResponse(t, *sent, tc.want)
	}
}

func clipCheckFileResponse(t *testing.T, packets []rdpVCTestPacket, want []byte) {
	t.Helper()
	var m channelMessage
	var p []byte
	var err error
	for _, packet := range packets {
		le := binary.LittleEndian
		p, err = m.staticChunk(packet.body(), le.Uint32(packet.wire), maxClipboardPDU, le.Uint32(packet.wire[4:]))
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(p, rdpTestClipPDU(9, 1, append([]byte{0x78, 0x56, 0x34, 0x12}, want...))) {
		t.Errorf("incorrect chunk response for %d bytes", len(want))
	}
}

func TestRDPClipboardFileRequestValidation(t *testing.T) {
	path := clipTestFile(t, "file", []byte("hello"))
	v, sent := testOfferedFiles(t, path)
	valid := clipTestRequest(0, 2, 5)
	fail := func(flags uint16, data []byte) {
		t.Helper()
		*sent = nil
		if err := v.receiveClipboard(rdpTestClipPDU(8, flags, data)); err != nil {
			t.Fatal(err)
		}
		if len(*sent) != 1 || !bytes.Equal((*sent)[0].body(), rdpTestClipPDU(9, 2, data[:4])) {
			t.Errorf("accepted flags %d request %x", flags, data)
		}
	}
	fail(0, valid) // file list not yet requested
	if err := v.receiveClipboard(rdpTestClipPDU(4, 0, []byte{1, 0xc0, 0, 0})); err != nil {
		t.Fatal(err)
	}
	fail(1, valid)
	for _, p := range [][]byte{
		valid[:23], append(bytes.Clone(valid), 1, 0, 0, 0), clipTestRequest(0, 3, 8),
		clipTestRequest(1, 1, 8), clipTestRequest(^uint32(0), 2, 1), clipTestRequest(0, 1, 9),
		clipTestRequest(0, 2, 0), clipTestRequest(0, 2, clipMaxData+1),
	} {
		fail(0, p)
	}
	for _, op := range []uint32{1, 2} {
		p := clipTestRequest(0, op, 8)
		p[12] = 6
		fail(0, p)
		p[12], p[16] = 0, 1
		fail(0, p)
	}
	if err := os.Truncate(path, 1); err != nil {
		t.Fatal(err)
	}
	fail(0, valid)
	if v.clipboard.files != nil {
		t.Fatal("kept a damaged source open")
	}
}
