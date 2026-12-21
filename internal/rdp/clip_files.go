package rdp

import (
	"encoding/binary"
	"time"
	"unicode/utf16"
)

const (
	clipStreamFiles    = 0x04
	clipNoFilePaths    = 0x08
	clipFileDescriptor = 0xc001 // our registered format ID for FileGroupDescriptorW
	clipFileSize       = 1
	clipFileRange      = 2
	clipFileAckTimeout = 10 * time.Second
	clipFileIdle       = 5 * time.Minute
	clipFileLifetime   = 24 * time.Hour // bound access even if the peer keeps polling
)

// The channel owns one offer, serialized by activeConn.wireMu. Timers only
// wake the writer, so a late callback can never discard a newer offer.
type clipboardFiles struct {
	items            []clipboardFile
	paste            *FilePaste
	done             chan error // cleared after the paste chord was sent
	timer            *time.Timer
	expires, limit   time.Time
	accepted, listed bool
}

func (c *clipboardChannel) offerFiles(items []clipboardFile, paste *FilePaste) <-chan error {
	c.dropFiles(ErrFileClipboardRejected)
	c.unicode, c.ansi = nil, nil
	c.offered, c.needsOffer = false, true
	if c.pending != 0 {
		c.superseded, c.next = true, 0
	}
	c.files = &clipboardFiles{
		items: items, paste: paste, done: make(chan error, 1),
		expires: time.Now().Add(clipFileAckTimeout),
		limit:   time.Now().Add(clipFileLifetime),
		timer:   time.AfterFunc(clipFileAckTimeout, c.wakeWriter),
	}
	c.servingFiles.Store(true)
	c.wakeWriter()
	return c.files.done
}

func (c *clipboardChannel) dropFiles(err error) {
	if f := c.files; f != nil {
		c.files = nil
		c.servingFiles.Store(false)
		c.offered, c.needsOffer = false, false
		f.timer.Stop()
		closeClipboardFiles(f.items)
		if f.done != nil {
			f.done <- err
		}
	}
}

func (c *clipboardChannel) expireFiles() {
	if c.files != nil && !time.Now().Before(c.files.expires) {
		c.dropFiles(ErrFileClipboardRejected)
	}
}

func (f *clipboardFiles) touch() {
	if f.done == nil {
		now := time.Now()
		idle := min(clipFileIdle, f.limit.Sub(now))
		f.expires = now.Add(idle)
		f.timer.Reset(idle)
	}
}

// CB_FORMAT_LIST_RESPONSE has no transaction ID. Count every outstanding
// list (including the initial empty one) and consume replies in wire order.
func (c *clipboardChannel) listResponse(flags uint16) {
	if c.listResponses == 0 {
		return
	}
	c.listResponses--
	if c.listResponses != 0 || !c.offered {
		return
	}
	if flags == clipFail {
		c.offered = false
		c.dropFiles(ErrFileClipboardRejected)
	} else if c.files != nil {
		c.files.accepted = true
		c.wakeWriter()
	}
}

func clipboardFileFormat(longNames bool) ([]byte, uint16) {
	const name = "FileGroupDescriptorW"
	p := binary.LittleEndian.AppendUint32(nil, clipFileDescriptor)
	if longNames {
		return append(p, rdpUTF16Bytes(utf16.Encode([]rune(name+"\x00")))...), 0
	}
	var short [32]byte
	copy(short[:], name)
	return append(p, short[:]...), 4 // CB_ASCII_NAMES
}

func (v *virtualChannels) serveClipboardDescriptors(format uint32) error {
	c := &v.clipboard
	f := c.files
	if format != clipFileDescriptor || !f.accepted {
		return v.sendClipboard(clipDataResponse, clipFail, nil)
	}
	// MS-RDPECLIP 2.2.5.2.3.1. Only a basename, size and normal attributes
	// are sent. Reserved fields and unused UTF-16 units stay zeroed.
	const stride = 592
	le := binary.LittleEndian
	p := make([]byte, 4+stride*len(f.items))
	le.PutUint32(p, uint32(len(f.items)))
	for i, item := range f.items {
		if !item.unchanged() {
			c.dropFiles(ErrFileClipboardSource)
			return v.sendClipboard(clipDataResponse, clipFail, nil)
		}
		desc := p[4+i*stride:][:stride]
		le.PutUint32(desc, 0x4044)    // FD_SHOWPROGRESSUI | FD_FILESIZE | FD_ATTRIBUTES
		le.PutUint32(desc[36:], 0x80) // FILE_ATTRIBUTE_NORMAL
		le.PutUint32(desc[68:], uint32(item.info.Size()))
		copy(desc[72:], rdpUTF16Bytes(utf16.Encode([]rune(item.info.Name()))))
	}
	if err := v.sendClipboard(clipDataResponse, clipOK, p); err != nil {
		return err
	}
	f.listed = true
	f.touch()
	return nil
}

func (v *virtualChannels) serveClipboardFile(flags uint16, data []byte) error {
	if len(data) < 4 {
		return protocolError("short RDP clipboard file request")
	}
	fail := func() error { return v.sendClipboard(clipFileResponse, clipFail, data[:4]) }
	c := &v.clipboard
	f := c.files
	// No clipDataId: clipboard locking was not negotiated.
	if flags != 0 || len(data) != 24 || !c.offered || f == nil || !f.listed {
		return fail()
	}
	le := binary.LittleEndian
	index, op := le.Uint32(data[4:]), le.Uint32(data[8:])
	if index >= uint32(len(f.items)) {
		return fail()
	}
	item := f.items[index]
	size := uint64(item.info.Size())
	offset, count := le.Uint64(data[12:]), le.Uint32(data[20:])
	var p []byte
	switch op {
	case clipFileSize:
		if offset != 0 || count != 8 {
			return fail()
		}
		p = le.AppendUint64(data[:4:4], size)
	case clipFileRange:
		if offset > size || count == 0 || count > clipMaxData {
			return fail()
		}
		p = make([]byte, 4+min(uint64(count), size-offset))
		copy(p, data[:4])
		if _, err := item.file.ReadAt(p[4:], int64(offset)); err != nil {
			c.dropFiles(ErrFileClipboardSource)
			return fail()
		}
	default:
		return fail()
	}
	if !item.unchanged() {
		c.dropFiles(ErrFileClipboardSource)
		return fail()
	}
	f.touch()
	return v.sendClipboard(clipFileResponse, clipOK, p)
}
