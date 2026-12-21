package rdp

// FileClipboardActive reports whether a file offer is waiting for the
// server or serving reads. Automatic text sync would revoke this offer.
func (s *Session) FileClipboardActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.connectedLocked()
	return c != nil && c.channels.clipboard.servingFiles.Load()
}

// FilePaste describes the local files checked for a single confirmation.
// It owns no open handles. Discard it on cancellation.
type FilePaste struct {
	session        *Session
	conn           *activeConn
	epoch          uint64
	sources        []clipboardSource
	used, canceled bool // protected by session.mu
}

// PrepareFilePaste snapshots regular file identities without reading contents
// or advertising anything. Pass Status.Connects from the start of the action.
// Run both this check and Paste off the UI thread.
func (s *Session) PrepareFilePaste(paths []string, connects int) (*FilePaste, error) {
	s.mu.Lock()
	c := s.connectedLocked()
	if c == nil || s.status.Connects != connects || !s.cfg.Clipboard || !c.cfg.Clipboard {
		s.mu.Unlock()
		return nil, ErrFileClipboardUnavailable
	}
	p := &FilePaste{session: s, conn: c, epoch: c.clipEpoch}
	s.mu.Unlock()

	c.wireMu.Lock()
	available := c.channels.clip != 0 && !c.channels.suspended &&
		c.channels.clipboard.ready && c.channels.clipboard.streamFiles
	c.wireMu.Unlock()
	if !available {
		return nil, ErrFileClipboardUnavailable
	}
	sources, err := clipboardSources(paths)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := p.checkLocked(true); err != nil {
		return nil, err
	}
	p.sources = sources
	return p, nil
}

// Cancel revokes a prepared or waiting paste up to the point where the
// writer starts sending Ctrl+V. Transfers already started continue.
func (p *FilePaste) Cancel() {
	p.session.mu.Lock()
	defer p.session.mu.Unlock()
	p.canceled = true
	p.conn.signal()
}

// Paste rechecks and pins the confirmed files, then waits for the server's
// format-list acknowledgement and one Ctrl+V. Success does not imply the
// remote application has read the files.
func (p *FilePaste) Paste() error {
	s, c := p.session, p.conn
	s.mu.Lock()
	if err := p.checkLocked(true); err != nil {
		s.mu.Unlock()
		return err
	}
	if p.used || c.openingFiles {
		s.mu.Unlock()
		return ErrFileClipboardRejected
	}
	p.used, c.openingFiles = true, true
	s.mu.Unlock()

	items, err := openClipboardFiles(p.sources)
	if err != nil {
		s.mu.Lock()
		c.openingFiles = false
		s.mu.Unlock()
		return err
	}
	done, err := p.install(items)
	if err != nil {
		closeClipboardFiles(items)
		return err
	}
	return <-done
}

func (p *FilePaste) install(items []clipboardFile) (<-chan error, error) {
	s, c := p.session, p.conn
	c.wireMu.Lock()
	defer c.wireMu.Unlock()
	s.mu.Lock()
	c.openingFiles = false
	if err := p.checkLocked(true); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if c.channels.suspended {
		s.mu.Unlock()
		return nil, ErrFileClipboardUnavailable
	}
	// This offer supersedes a text update queued before preparation.
	c.requests.clipboard, c.requests.hasClip = "", false
	s.mu.Unlock()
	return c.channels.clipboard.offerFiles(items, p), nil
}

func (p *FilePaste) checkLocked(waiting bool) error {
	s, c := p.session, p.conn
	if s.connectedLocked() != c || !s.cfg.Clipboard || !c.cfg.Clipboard {
		return ErrFileClipboardUnavailable
	}
	if c.clipEpoch != p.epoch || waiting && p.canceled {
		return ErrFileClipboardRejected
	}
	return nil
}

// All channel access takes wireMu before Session.mu. Revocation from the UI
// only changes the epoch and wakes the writer. Check it on the reader too,
// so a request racing the writer cannot retrieve a superseded file.
func (s *Session) checkFilePaste(c *activeConn) {
	clip := &c.channels.clipboard
	if f := clip.files; f != nil {
		s.mu.Lock()
		err := f.paste.checkLocked(f.done != nil)
		s.mu.Unlock()
		if err != nil {
			clip.dropFiles(err)
		}
		clip.expireFiles()
	}
}

// The writer sends the chord separately from pending input so it can never
// overtake the offer or be split across two input packets.
func (s *Session) flushFilePaste(c *activeConn) error {
	s.checkFilePaste(c)
	clip := &c.channels.clipboard
	f := clip.files
	if f == nil || f.done == nil {
		return nil
	}
	if !f.accepted {
		return c.channels.announceClipboard()
	}
	for _, item := range f.items {
		if !item.unchanged() {
			clip.dropFiles(ErrFileClipboardSource)
			return nil
		}
	}
	s.mu.Lock()
	err := f.paste.checkLocked(true)
	pending := len(c.requests.input) > 0 || c.requests.overflow
	keys := pasteKeys(c.held.keys)
	s.mu.Unlock()
	if pending {
		return nil // queued input has already signalled another flush
	}
	if err != nil {
		clip.dropFiles(err)
		return nil
	}
	if len(keys) == 0 {
		clip.dropFiles(ErrFileClipboardRejected)
		return nil
	}
	if err := c.sendInput(keys); err != nil {
		return err
	}
	f.done <- nil
	f.done = nil
	f.touch()
	return nil
}

func pasteKeys(held map[wireInput]bool) []wireInput {
	ctrl := scanInput(0x1d, false, false, true)
	for key := range held {
		if key != ctrl && key != scanInput(0x1d, true, false, true) {
			return nil
		}
	}
	v := scanInput(0x2f, false, false, true)
	up := scanInput(0x2f, false, false, false)
	if len(held) != 0 {
		return []wireInput{v, up} // leave a physical Ctrl down until key-up
	}
	return []wireInput{ctrl, v, up, scanInput(0x1d, false, false, false)}
}

func (s *Session) endFileClipboard(c *activeConn) {
	c.wireMu.Lock()
	defer c.wireMu.Unlock()
	s.mu.Lock()
	if s.run != nil && s.run.conn == c {
		s.run.conn = nil
	}
	s.mu.Unlock()
	c.channels.clipboard.dropFiles(ErrFileClipboardUnavailable)
}
