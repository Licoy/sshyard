package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/icons"
	"github.com/Licoy/sshyard/internal/layout"
	"github.com/Licoy/sshyard/internal/session"
	"github.com/Licoy/sshyard/internal/sftpsvc"
	"github.com/Licoy/sshyard/internal/theme"
	"github.com/Licoy/sshyard/locales"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sideList is what each side of a files pane lists: its folder, the
// entries in it, those chosen, by name, and the one last chosen (cursor,
// "" for none), which the keys move from.
type sideList struct {
	dir        string
	entries    []sftpsvc.Entry
	showHidden bool
	cursor     string
	chosen     *ui.Set[string]
	// columns are the widths and the order the user gave the columns.
	columns *ui.Signal[ui.TableLayout]
	// listed are the entries as the folder listed them, folders first by
	// name. entries are the visible ones in sorted order. Clicking a
	// column sorts by it, reverses the order, then restores the listing order.
	listed       []sftpsvc.Entry
	sort, sorted ui.SortOrder
	// reveal is the name chosen once the folder lists, for an entry gone
	// to from the breadcrumbs, and scrollTo the one then scrolled to.
	reveal, scrollTo string
	// refocus gives the rows the keys back as their menu closes.
	refocus bool
	// cols are the columns the table shows (tableColumns).
	cols []string
	// sizes are the sizes of folders here calculated on request, by name.
	sizes map[string]*dirSize
	// typing shows a field to type a path in place of the breadcrumbs,
	// typed its text; typings counts the times it opened, which keys the
	// field.
	typing   bool
	typed    string
	typings  int
	typeHold focusHold
	// search, while set, shows in place of the rows; searches counts the
	// times it opened, which keys its field.
	search   *fileSearch
	searches int
}

// dirSize is the size of a folder, calculated on request.
type dirSize struct {
	size     int64
	counting bool
	cancel   context.CancelFunc
}

// dropSizes stops the folder sizes being calculated and forgets them all.
func (sd *sideList) dropSizes() {
	for _, d := range sd.sizes {
		if d.cancel != nil {
			d.cancel()
		}
	}
	sd.sizes = nil
}

// show lists es as the side's folder dir. The entries chosen stay chosen
// in the folder they were chosen in, while they are there; reveal, when
// set, is chosen instead.
func (sd *sideList) show(dir string, es []sftpsvc.Entry) {
	if dir != sd.dir {
		sd.chosen.Clear()
		sd.dropSizes()
	}
	sd.dir, sd.listed, sd.cursor = dir, es, ""
	sd.refreshEntries()
	if name := sd.reveal; name != "" {
		sd.reveal = ""
		if i := slices.IndexFunc(sd.entries, func(e sftpsvc.Entry) bool { return e.Name == name }); i >= 0 {
			sd.only(i)
			sd.scrollTo = name
		}
	}
}

func (sd *sideList) refreshEntries() {
	sd.entries = sortedEntries(visibleEntries(sd.listed, sd.showHidden), sd.sorted)
	if sd.chosen.Len() == 0 {
		return
	}
	there := make(map[string]bool, len(sd.entries))
	for _, e := range sd.entries {
		there[e.Name] = true
	}
	for _, name := range sd.chosen.Keys() {
		if !there[name] {
			sd.chosen.Delete(name)
		}
	}
}

// resort sorts the entries as the table's header was clicked to: by a
// column, ascending, then descending, then in the order listed. The row
// last chosen stays so.
func (sd *sideList) resort() {
	if sd.sort == sd.sorted {
		return
	}
	if sd.sort.Column == sd.sorted.Column && sd.sorted.Descending && !sd.sort.Descending {
		sd.sort = ui.SortOrder{} // the third click
	}
	sd.sorted = sd.sort
	sd.entries = sortedEntries(visibleEntries(sd.listed, sd.showHidden), sd.sorted)
}

// sel is the row last chosen, -1 for none.
func (sd *sideList) sel() int {
	if sd.cursor == "" {
		return -1
	}
	return slices.IndexFunc(sd.entries, func(e sftpsvc.Entry) bool { return e.Name == sd.cursor })
}

// unchoose chooses no row.
func (sd *sideList) unchoose() {
	sd.chosen.Clear()
	sd.cursor = ""
}

func visibleEntries(es []sftpsvc.Entry, showHidden bool) []sftpsvc.Entry {
	if showHidden {
		return es
	}
	return slices.DeleteFunc(slices.Clone(es), sftpsvc.Entry.IsHidden)
}

func (sd *sideList) setShowHidden(show bool) {
	if sd.showHidden == show {
		return
	}
	sd.showHidden = show
	sd.refreshEntries()
	if sd.sel() < 0 {
		sd.cursor = ""
	}
	if sd.search != nil {
		sd.search.clear()
	}
}

// sortedEntries are es sorted by the column o names, folders still first
// and names breaking ties; es as they are for no column.
func sortedEntries(es []sftpsvc.Entry, o ui.SortOrder) []sftpsvc.Entry {
	if o.Column == "" {
		return es
	}
	out := slices.Clone(es)
	slices.SortStableFunc(out, func(a, b sftpsvc.Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		var r int
		switch o.Column {
		case colSize:
			if !a.IsDir { // a folder's size is not its contents'
				r = cmp.Compare(a.Size, b.Size)
			}
		case colModified:
			r = a.ModTime.Compare(b.ModTime)
		case colPerm:
			r = cmp.Compare(a.Mode.Perm(), b.Mode.Perm())
		}
		r = cmp.Or(r, cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
		if o.Descending {
			r = -r
		}
		return r
	})
	return out
}

// only chooses row i alone.
func (sd *sideList) only(i int) {
	sd.unchoose()
	if i >= 0 && i < len(sd.entries) {
		sd.cursor = sd.entries[i].Name
		sd.chosen.Add(sd.cursor)
	}
}

// picked are the entries chosen, in the order the side lists them.
func (sd *sideList) picked() []sftpsvc.Entry {
	if sd.chosen.Len() == 0 {
		return nil
	}
	var out []sftpsvc.Entry
	for _, e := range sd.entries {
		if sd.chosen.Has(e.Name) {
			out = append(out, e)
		}
	}
	return out
}

// paths are the paths of es in the side's folder.
func (sd *sideList) paths(remote bool, es []sftpsvc.Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = sidePath(remote, sd.dir, e.Name)
	}
	return out
}

// remoteSide is the remote half of a files pane, on its SFTP client.
type remoteSide struct {
	sideList
	client   *sftpsvc.Client
	home     string // the server's home folder, once connected
	start    string // the folder to open on, "~" under home; "" for the host's
	connects int    // the connection the client is on
	opening  bool
	err      string
	openErr  error // container open failed; wait for refresh or a new connection
	// listErr says err came from listing this side. A list that works
	// clears only that, so a plan or transfer error survives the refresh
	// a finished transfer triggers in the same frame.
	// shortcut: it also stays across a later folder change, until the next plan, delete, or reconnect.
	listErr bool
	// unfinished are saves in dir a cut left undone: the file missing,
	// its old version at a backup, to restore or discard.
	unfinished []sftpsvc.Unfinished
	// fixing is a restore or discard under way.
	fixing bool
	// sudoHeld stops SFTP opening again on this connection after sudo
	// failed (Host.SFTPSudo), until the user answers or retries.
	sudoHeld bool
	// listSeq counts the listings asked for: only the last one shows.
	listSeq int
	// cache is the last listing of the folders gone to on client, the
	// latest last, at most dirCacheMax: one gone to again shows at once,
	// while it is listed anew.
	cache []dirListing
}

// dirCacheMax is how many folders a files pane remembers the listing of.
const dirCacheMax = 32

// dirListing is a folder as it last listed.
type dirListing struct {
	dir        string
	entries    []sftpsvc.Entry
	unfinished []sftpsvc.Unfinished
}

// cached is the listing of dir remembered.
func (s *remoteSide) cached(dir string) (dirListing, bool) {
	i := slices.IndexFunc(s.cache, func(l dirListing) bool { return l.dir == dir })
	if i < 0 {
		return dirListing{}, false
	}
	return s.cache[i], true
}

// remember keeps l as the latest listing of its folder, forgetting the
// one used longest ago past dirCacheMax.
func (s *remoteSide) remember(l dirListing) {
	s.cache = slices.DeleteFunc(s.cache, func(c dirListing) bool { return c.dir == l.dir })
	if len(s.cache) >= dirCacheMax {
		s.cache = slices.Delete(s.cache, 0, len(s.cache)-dirCacheMax+1)
	}
	s.cache = append(s.cache, l)
}

// forget drops the listings of dir, and of the folders under it when
// under is set.
func (s *remoteSide) forget(dir string, under bool) {
	s.cache = slices.DeleteFunc(s.cache, func(l dirListing) bool {
		return l.dir == dir || under && remoteUnder(l.dir, dir)
	})
}

// remoteUnder says the server path p is inside the folder dir.
func remoteUnder(p, dir string) bool {
	if dir == "/" {
		return p != "/" && strings.HasPrefix(p, "/")
	}
	return strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// localSide is the local half of a files pane.
type localSide struct {
	sideList
	err string
	// listErr says err came from listing this side. A list that works
	// clears only that, so a plan or transfer error survives the refresh
	// a finished transfer triggers in the same frame.
	// shortcut: it also stays across a later folder change, until the next plan, delete, or reconnect.
	listErr bool
	loaded  bool
	// drivesView is set when the local side is at the Windows "This PC"
	// logical drives list rather than inside a concrete folder.
	drivesView    bool
	drives        []sftpsvc.Drive
	drivesAt      time.Time
	drivesLoading bool
	driveSeq      int
	driveCancel   context.CancelFunc
	// driveSel is the root of the drive chosen, "" for none.
	driveSel     string
	driveColumns *ui.Signal[ui.TableLayout]
	driveCols    []string
}

// filesState is what a files pane keeps: both sides, its transfers and
// its dialogs. Each files pane has its own.
type filesState struct {
	remote      remoteSide
	local       localSide
	localActive bool
	transfers   *sftpsvc.Transfers
	// zoomWheel zooms the rows with the wheel and pinches (filesZoomInput).
	zoomWheel wheelZoom
	// ask is the open name or mode dialog (new folder or file, rename,
	// permissions), del the delete confirmation, conflict the same-name
	// dialog of a transfer being planned.
	ask          *nameAsk
	askOpen      bool
	del          *deleteAsk
	delOpen      bool
	conflict     *conflictAsk
	conflictOpen bool
	compare      *compareAsk
	// unsafeDst confirms uploading or copying into world-writable non-sticky
	// remote folders (such as 0777); trustedUnsafeDirs remembers folders
	// approved for this pane's session.
	unsafeDst         *unsafeDstAsk
	unsafeDstOpen     bool
	trustedUnsafeDirs map[string]bool
	// open confirms opening a large file in the editor
	open     *openAsk
	openOpen bool
	// with asks how to open a file and copies holds its local working copies.
	with           *withAsk
	withOpen       bool
	copies         localCopies
	edits          []*extEdit
	extWatchCancel context.CancelFunc
	extWatchScan   chan []extPoll
	extCloseAsk    bool
	extView        extView
	extCloseDo     func()
	// names are the server's user and group names, by ID, once read.
	names *idNames
	// skipped is what the last download planned left out, shown until
	// dismissed or the next download (planned, failing to be, or its
	// question about files already there canceled).
	skipped []sftpsvc.Skip
	// skippedCopy says skipped is from a copy from another server (or
	// folder of this one) rather than a download.
	skippedCopy bool
	// uploadSkipped holds the relative paths filtered out by the last upload plan.
	uploadSkipped []string
	// uploadSkippedOpen says the upload's notice lists what it left out.
	uploadSkippedOpen bool
	// planning is the transfer being planned, until it is ready, fails or
	// is canceled (a newer one cancels it too).
	planning *planRun
	// noFollow is set when the pane stopped following the terminal, and
	// followed is the directory it last went to for it
	noFollow bool
	followed string
	// twoWay is explicitly bound for this connection only. Before the
	// next terminal input, reports can still be echoes of earlier cds.
	twoWay *folderTerminal
	echoes []folderEcho
	// noReportHidden hides the line saying the terminal followed does not
	// report its directory, snippetOpen is its sheet with the snippet.
	// slowHidden hides the line saying it would follow faster if the
	// terminal reported its directory.
	noReportHidden bool
	slowHidden     bool
	snippetOpen    bool
	// queueOpen is the transfers sheet, batchOpen the batches opened or
	// closed in it by hand (see groupTransfers).
	queueOpen bool
	batchOpen map[int]bool
	// done is how many transfers were done when the sides were last
	// listed again for them, at refreshed.
	done      int
	refreshed time.Time
	// working is the compression or extraction under way; compress,
	// info and preview are their dialogs.
	working       *fileWork
	archiveResult *archiveResult
	compress      *compressAsk
	compressOpen  bool
	info          *infoAsk
	infoOpen      bool
	preview       *previewState
	previewOpen   bool
	// crumbHover is the crumb the pointer rests on, since crumbSince;
	// crumbLeft when it left the crumb whose menu shows and the menu;
	// crumbHold a crumb clicked, which shows no menu until left. peek is
	// the folder a crumb's menu lists.
	crumbHover string
	crumbSince time.Time
	crumbLeft  time.Time
	crumbHold  string
	peek       peekList
	// pub is the SFTP client for the transfers, which run off the UI
	// thread.
	pub struct {
		sync.Mutex
		client   *sftpsvc.Client
		connects int
		err      error
	}
}

func newFilesState(onChange func()) *filesState {
	fs := &filesState{transfers: &sftpsvc.Transfers{OnChange: onChange}}
	for _, sd := range []*sideList{&fs.remote.sideList, &fs.local.sideList} {
		sd.showHidden = true
		sd.chosen = ui.NewSet[string]()
		sd.columns = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	}
	fs.local.driveColumns = ui.NewSignalFunc(ui.TableLayout{}, ui.TableLayout.Equal)
	return fs
}

// side is the local or the remote side's list.
func (fs *filesState) side(remote bool) *sideList {
	if remote {
		return &fs.remote.sideList
	}
	return &fs.local.sideList
}

func (fs *filesState) close() {
	fs.cancelCompare()
	if fs.planning != nil {
		fs.planning.cancel()
		fs.planning = nil
	}
	fs.stopExternalEdits()
	fs.transfers.CancelAll()
	if fs.working != nil {
		fs.working.cancel()
		fs.working = nil
	}
	fs.archiveResult = nil
	if fs.info != nil && fs.info.cancel != nil {
		fs.info.cancel()
	}
	fs.closePreview()
	fs.remote.dropSizes()
	fs.local.dropSizes()
	fs.local.stopDrives()
	fs.remote.closeSearch()
	fs.local.closeSearch()
	fs.copies.close()
	fs.pub.Lock()
	fs.pub.client = nil
	fs.pub.Unlock()
	if fs.remote.client != nil {
		fs.remote.client.Close()
	}
}

// publish makes c the client transfers use.
func (fs *filesState) publish(c *sftpsvc.Client, connects int, err error) {
	fs.pub.Lock()
	fs.pub.client, fs.pub.connects, fs.pub.err = c, connects, err
	fs.pub.Unlock()
}

// transferClient is a files pane's Transfers.Client: the pane's SFTP
// client once it is open on the connection there is now, waiting while
// the pane connects or reconnects.
func (a *App) transferClient(cn *conn) func(context.Context) (*sftpsvc.Client, error) {
	return func(ctx context.Context) (*sftpsvc.Client, error) {
		for {
			st := cn.s.Status()
			switch st.State {
			case session.Failed, session.Disconnected, session.Closed, session.Exited:
				if st.Err != nil {
					return nil, st.Err
				}
				return nil, errors.New("sftp: " + st.State.String())
			}
			cn.fs.pub.Lock()
			c, n, err := cn.fs.pub.client, cn.fs.pub.connects, cn.fs.pub.err
			cn.fs.pub.Unlock()
			if (c != nil || err != nil) && st.State == session.Connected && n == st.Connects {
				return c, err
			}
			if st.State == session.Connected {
				// the pane may not be showing, to open SFTP itself
				a.post(func() { a.ensureSFTP(cn) })
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
}

// filesProtocol is how a host's files panes reach its files.
func filesProtocol(p assets.FileProtocol) sftpsvc.Protocol {
	switch p {
	case assets.FileSFTP:
		return sftpsvc.SFTPOnly
	case assets.FileSCP:
		return sftpsvc.SCPOnly
	}
	return sftpsvc.Auto
}

// ensureSFTP opens SFTP on the pane's connection, again after it
// reconnected.
func (a *App) ensureSFTP(cn *conn) {
	s := &cn.fs.remote
	st := cn.s.Status()
	h := a.liveHost(cn.host)
	target := cn.dockerTarget
	sudo := target == nil && h.SFTPSudo && h.SSH()
	proto := filesProtocol(h.FileProtocol)
	if st.State != session.Connected || s.opening {
		return
	}
	if s.connects == st.Connects && (s.openErr != nil || s.client != nil &&
		(target != nil || s.client.Sudo() == sudo && (sudo || s.client.Protocol() == proto))) {
		return
	}
	if sudo && s.sudoHeld && s.client == nil && s.connects == st.Connects {
		return
	}
	if s.client != nil {
		cn.fs.publish(nil, 0, nil)
		s.client.Close()
		s.client = nil
	}
	// What was listed on another connection may have changed since.
	s.cache = nil
	client := cn.s.Client()
	if client == nil {
		return
	}
	s.opening, s.err, s.listErr, s.openErr = true, "", false, nil
	connects := st.Connects
	dir, start, asked := s.dir, cn.host.RemoteDir, s.start != ""
	if asked {
		start = s.start
	}
	if target != nil {
		start = ""
	}
	go func() {
		var c *sftpsvc.Client
		var err error
		var pass string
		var typed bool
		switch {
		case target != nil:
			ctx, cancel := context.WithTimeout(context.Background(), dockerTimeout)
			c, err = sftpsvc.NewContainer(ctx, client, target.command, target.id)
			cancel()
		case sudo:
			pass, typed = a.sudoPassword(h)
			c, err = sftpsvc.NewSudo(context.Background(), client, pass)
		default:
			c, err = sftpsvc.NewProtocol(context.Background(), client, proto)
		}
		var home string
		var es []sftpsvc.Entry
		var un []sftpsvc.Unfinished
		var startErr error
		if err == nil {
			home, err = c.Home()
		}
		listed := false
		if err == nil && dir == "" && start != "" {
			// The host's folder, or home when it cannot be listed.
			d := remoteStart(home, start)
			if es, un, err = c.ListUnfinished(d); err == nil {
				dir, listed = d, true
			} else {
				if asked {
					startErr = err
				}
				err = nil
			}
		}
		if err == nil && !listed {
			if dir == "" {
				dir = home
			}
			es, un, err = c.ListUnfinished(dir)
		}
		a.post(func() {
			s.opening = false
			if a.conns[cn.id] != cn || cn.s.Client() != client || cn.s.Status().Connects != connects {
				if c != nil {
					c.Close()
				}
				return
			}
			if err != nil {
				s.err, s.listErr = err.Error(), true
				if c != nil {
					c.Close()
				}
				s.connects = connects
				if target != nil {
					s.openErr = err
					cn.fs.publish(nil, connects, err)
				}
				if errors.Is(err, sftpsvc.ErrSudo) || errors.Is(err, sftpsvc.ErrSudoPassword) {
					a.sudoFailed(cn, h, err, pass != "", typed)
				}
				return
			}
			s.sudoHeld = false
			s.client, s.connects, s.unfinished, s.home = c, connects, un, home
			s.listSeq++
			s.cache = []dirListing{{dir: dir, entries: es, unfinished: un}}
			s.show(dir, es)
			s.start = ""
			if startErr != nil {
				s.err, s.listErr = startErr.Error(), true
			}
			cn.fs.publish(c, connects, nil)
			if cn.kind == layout.Files {
				a.readNames(cn, c)
			}
		})
	}()
}

// idNames are a server's user and group names, by ID.
type idNames struct{ users, groups map[uint32]string }

// readNames reads the names of the users and groups of the server of c,
// the pane's SFTP client, for the owners of its files.
func (a *App) readNames(cn *conn, c *sftpsvc.Client) {
	go func() {
		users, groups := c.Names()
		a.post(func() {
			if cn.fs.remote.client == c {
				cn.fs.names = &idNames{users, groups}
			}
		})
	}()
}

// listUnfinished lists a server folder and the saves left undone in it;
// tests stand in for it.
var listUnfinished = (*sftpsvc.Client).ListUnfinished

// listRemote lists the server folder dir. A folder gone to again shows as
// it last listed at once, then as it lists now; only the listing asked
// for last shows. Listing the folder shown again, as after a change in
// it, forgets what was remembered of the folders under it.
func (a *App) listRemote(s *remoteSide, dir string) {
	a.listRemoteThen(s, dir, nil)
}

// Only a fresh, successful server listing can complete a user navigation.
// The cached preview, a refresh and a listing superseded since cannot.
func (a *App) listRemoteThen(s *remoteSide, dir string, listed func()) {
	c := s.client
	if c == nil {
		return
	}
	s.listSeq++
	seq := s.listSeq
	var back *dirListing
	if dir == s.dir {
		s.forget(dir, true)
	} else if l, ok := s.cached(dir); ok {
		back = &dirListing{dir: s.dir, entries: s.listed, unfinished: s.unfinished}
		name := s.reveal
		s.unfinished = l.unfinished
		s.show(dir, l.entries)
		if name != "" && s.sel() < 0 {
			// Not there yet: maybe in the listing to come.
			s.reveal = name
		}
	}
	go func() {
		es, un, err := listUnfinished(c, dir)
		a.post(func() {
			if s.listSeq != seq || s.client != c {
				return
			}
			if err != nil {
				s.forget(dir, true)
				if back != nil && s.dir == dir {
					// Gone since: back where it was, as when nothing
					// was remembered.
					s.unfinished = back.unfinished
					s.show(back.dir, back.entries)
				}
				s.err, s.listErr = err.Error(), true
				return
			}
			if s.listErr {
				s.err, s.listErr = "", false
			}
			s.remember(dirListing{dir: dir, entries: es, unfinished: un})
			s.unfinished = un
			s.show(dir, es)
			if listed != nil {
				listed()
			}
		})
	}()
}

// remoteStart is the server folder a host's RemoteDir names: "~" and a
// relative path are under home.
func remoteStart(home, dir string) string {
	if dir == "~" {
		return home
	}
	dir = strings.TrimPrefix(dir, "~/")
	if path.IsAbs(dir) {
		return path.Clean(dir)
	}
	return path.Join(home, dir)
}

// localStart is the folder of this computer a host's LocalDir names: "~"
// and a relative path are under home.
func localStart(home, dir string) string {
	if dir == "~" {
		return home
	}
	if len(dir) > 1 && dir[0] == '~' && os.IsPathSeparator(dir[1]) {
		dir = dir[2:]
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	return filepath.Join(home, dir)
}

// listLocalFirst lists the local side of the files pane cn for the first
// time: in its host's LocalDir, else the folder last gone to in any files
// pane, else the download folder, passing over those unset or unavailable.
func (a *App) listLocalFirst(cn *conn) {
	l := &cn.fs.local
	if l.dir != "" {
		a.showLocal(l, l.dir)
		return
	}
	start := func(dir string) bool {
		es, err := sftpsvc.ListLocal(dir)
		if err != nil {
			return false
		}
		l.loaded = true
		l.show(dir, es)
		return true
	}
	if cn.host.LocalDir != "" && start(localStart(a.localHome(), cn.host.LocalDir)) {
		return
	}
	if last := a.settings.FilesLocalDir; last != "" && dirAnswers(last) && start(last) {
		return
	}
	a.showLocal(l, a.downloadsDir())
}

// dirAnswers reports whether dir is a folder that can be reached at once.
// The last folder is opened without being asked for, so one on a network
// drive gone since must not hold the window up.
func dirAnswers(dir string) bool {
	ok := make(chan bool, 1)
	go func() { ok <- isDownloadDir(dir) }()
	select {
	case r := <-ok:
		return r
	case <-time.After(time.Second):
		return false
	}
}

// listLocal goes to the folder dir on a local side, and remembers it for
// the next files pane. Listing the folder shown again is not going there:
// another pane may have gone elsewhere since.
func (a *App) listLocal(l *localSide, dir string) {
	from := l.dir
	a.showLocal(l, dir)
	if l.listErr || l.dir == from || l.dir == a.settings.FilesLocalDir || !filepath.IsAbs(l.dir) {
		return
	}
	st := a.settings
	st.FilesLocalDir = l.dir
	a.ApplySettings(st)
}

// showLocal lists the folder dir on a local side.
func (a *App) showLocal(l *localSide, dir string) {
	if dir == "" {
		dir = a.localHome()
	}
	es, err := sftpsvc.ListLocal(dir)
	l.loaded = true
	if err != nil {
		l.err, l.listErr = err.Error(), true
		return
	}
	l.drivesView, l.driveSel = false, ""
	if l.listErr {
		l.err, l.listErr = "", false
	}
	l.show(dir, es)
}

// goTo is a user navigation. Refreshes and terminal reports use listRemote.
func (a *App) goTo(cn *conn, remote bool, dir string) {
	if remote {
		a.listRemoteThen(&cn.fs.remote, dir, a.followNavigation(cn, dir))
	} else {
		a.listLocal(&cn.fs.local, dir)
	}
}

// listAgain lists a side's folder again.
func (a *App) listAgain(cn *conn, remote bool) {
	if !remote {
		a.refreshLocal(&cn.fs.local)
		return
	}
	if s := &cn.fs.remote; s.openErr != nil {
		s.openErr = nil
		cn.fs.publish(nil, 0, nil)
		a.ensureSFTP(cn)
		return
	}
	a.listRemote(&cn.fs.remote, cn.fs.remote.dir)
}

// Upload copies local files and folders into the remote folder dir,
// asking about those already there.
func (a *App) Upload(cn *conn, paths []string, dir string) {
	a.plan(cn, nil, sftpsvc.Upload, paths, dir)
}

// Download copies remote files and folders into the local folder dir,
// asking about those already there.
func (a *App) Download(cn *conn, paths []string, dir string) {
	a.plan(cn, nil, sftpsvc.Download, paths, dir)
}

// Relay copies files and folders of the server of the files pane from
// into the folder dir of the server of the files pane to, asking about
// those already there, in to's queue. Each file streams from one
// server's SFTP channel to the other's through this app's memory:
// nothing is saved on this computer, and neither server logs into the
// other or is given any credential. from may be to (another folder of
// the same server), where a folder is not copied into itself.
func (a *App) Relay(from, to *conn, paths []string, dir string) {
	if from == nil || from.fs == nil || to.fs == nil || len(paths) == 0 || dir == "" {
		return
	}
	if sameServer(from, to) {
		if err := sftpsvc.CheckInto(paths, dir); err != nil {
			a.filesErr(to, true, err)
			return
		}
	}
	a.plan(to, from, sftpsvc.Relay, paths, dir)
}

// sameServer says the files panes from and to are on the same server as
// the same user: the same pane, connection or saved host.
func sameServer(from, to *conn) bool {
	return sameContainer(from.dockerTarget, to.dockerTarget) &&
		(from == to || from.s != nil && from.s == to.s || from.host.ID != "" && from.host.ID == to.host.ID)
}

// plan lists what a transfer of paths into dir copies, then asks about
// what is already there and queues the rest in cn's queue. A Relay's
// paths are on the server of from.
func (a *App) plan(cn, from *conn, d sftpsvc.Direction, paths []string, dir string) {
	c := cn.fs.remote.client
	if c == nil || len(paths) == 0 || dir == "" {
		return
	}
	var src *sftpsvc.Client
	if d == sftpsvc.Relay {
		if src = from.fs.remote.client; src == nil {
			return
		}
	}
	cn.fs.cancelCompare()
	if cn.fs.planning != nil {
		cn.fs.planning.cancel()
	}
	// The previous failure is done with; this plan's own failure, if it
	// has one, is set when it finishes and must survive the refresh.
	remote := d != sftpsvc.Download
	a.filesErr(cn, remote, nil)
	ctx, cancel := context.WithCancel(context.Background())
	run := &planRun{dir: d, cancel: cancel}
	cn.fs.planning = run
	uploadOpts := a.settings.UploadFilterOptions()
	go func() {
		defer cancel()
		var items []sftpsvc.Item
		var skips []sftpsvc.Skip
		var uploadSkips []string
		var unsafeDirs []string
		var err error
		switch d {
		case sftpsvc.Upload:
			items, uploadSkips, err = c.PlanUpload(ctx, paths, dir, uploadOpts)
		case sftpsvc.Relay:
			items, skips, err = src.PlanRelay(ctx, paths, c, dir)
		default:
			items, skips, err = c.PlanDownload(ctx, paths, dir)
		}
		if err == nil && d != sftpsvc.Download {
			unsafeDirs, err = c.UnsafeDestinations(ctx, items)
		}
		a.post(func() {
			if cn.fs.planning != run {
				return // canceled, or a newer plan took its place
			}
			cn.fs.planning = nil
			if d == sftpsvc.Upload {
				cn.fs.uploadSkipped, cn.fs.uploadSkippedOpen = nil, false
				if err == nil {
					cn.fs.uploadSkipped = uploadSkips
				}
			} else {
				// this plan's skips, none when it failed: not the last one's
				cn.fs.skipped, cn.fs.skippedCopy = skips, d == sftpsvc.Relay
			}
			if err != nil {
				a.filesErr(cn, remote, err)
				return
			}
			ask := &conflictAsk{dir: d, items: items, choice: make([]resolution, len(items))}
			if d == sftpsvc.Relay {
				ask.from, ask.fromName = a.transferClient(from), from.host.Label()
			}
			a.checkUnsafeDst(cn, ask, unsafeDirs)
		})
	}()
}

// planRun is a transfer being planned.
type planRun struct {
	dir    sftpsvc.Direction
	cancel context.CancelFunc
}

// filesErr shows err on the side a step was on. A nil err clears that
// side. The error is not a listing error, so a refresh leaves it.
// In an editor window, which shows no sides, a failure shows as a toast.
func (a *App) filesErr(cn *conn, remote bool, err error) {
	if cn.ed != nil {
		if err != nil {
			a.editorToast(cn, func(m locales.Messages) ui.Toast {
				return ui.Toast{Title: m.ErrGeneric(securityErrorText(m, err)), Type: "error"}
			})
		}
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if remote {
		cn.fs.remote.err, cn.fs.remote.listErr = msg, false
	} else {
		cn.fs.local.err, cn.fs.local.listErr = msg, false
	}
	a.invalidate()
}

// enqueue makes the folders of a plan resolved and queues its files, as
// one batch.
func (a *App) enqueue(cn *conn, ask *conflictAsk) {
	ts := cn.fs.transfers
	batch, get := ts.NewBatch(), ts.Client
	up := ask.dir != sftpsvc.Download // made on the server: an upload's or a relay's
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		c, err := get(ctx)
		if err != nil {
			a.post(func() { a.filesErr(cn, up, err) })
			return
		}
		chosen := map[string]bool{}
		taken := func(p string) bool {
			if chosen[p] {
				return true
			}
			if up {
				return c.Exists(p)
			}
			return sftpsvc.LocalExists(p)
		}
		for i, it := range ask.items {
			switch {
			case it.IsDir && up:
				err = c.MkdirAll(it.Dst)
			case it.IsDir:
				err = sftpsvc.MkdirAllLocal(it.Dst)
			case ask.choice[i] == resSkip:
			default:
				if ask.choice[i] == resRename {
					it.Dst = sftpsvc.UniqueName(it.Dst, up, taken)
				}
				chosen[it.Dst] = true
				allowUnsafe := up && ask.allowsUnsafe(it.Dst)
				switch {
				case ask.checked(i):
					batch.AddChecked(ask.dir, it, allowUnsafe)
				case ask.dir == sftpsvc.Relay:
					batch.AddRelay(ask.from, ask.fromName, it, allowUnsafe)
				default:
					batch.Add(ask.dir, it, allowUnsafe)
				}
			}
			if err != nil {
				a.post(func() { a.filesErr(cn, up, err) })
				return
			}
		}
		a.post(func() { a.refreshSides(cn) })
	}()
}

// refreshSides lists both sides of a files pane again: the local side
// once it has shown. An editor window lists its folders again.
func (a *App) refreshSides(cn *conn) {
	if cn.ed != nil {
		a.treeReload(cn)
		return
	}
	fs := cn.fs
	if fs.local.loaded {
		a.refreshLocal(&fs.local)
	}
	if fs.remote.client != nil {
		a.listRemote(&fs.remote, fs.remote.dir)
	}
}

// Mkdir makes a folder on one side of a files pane and lists it again.
func (a *App) Mkdir(cn *conn, remote bool, name string) error {
	fs := cn.fs
	if !remote {
		if fs.local.drivesView || fs.local.dir == "" {
			return errLocalDirNotDir
		}
		if _, err := sftpsvc.MkdirPathLocal(fs.local.dir, name); err != nil {
			return err
		}
		a.listLocal(&fs.local, fs.local.dir)
		return nil
	}
	s := &fs.remote
	if s.client == nil {
		return session.ErrNoCredentials
	}
	if _, err := s.client.MkdirPath(s.dir, name); err != nil {
		return err
	}
	a.listRemote(s, s.dir)
	return nil
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	f, i := float64(n), 0
	for f >= unit && i < 4 {
		f /= unit
		i++
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " " + "BKMGT"[i:i+1] + "B"
}

// filesDrag is rows dragged from one side of a files pane to the other
// side, of the same files pane or another one.
type filesDrag struct {
	pane   int
	remote bool
	paths  []string
}

// sidePath is the path of the entry in the folder dir of a side.
func sidePath(remote bool, dir, name string) string {
	if remote {
		return sftpsvc.RemoteJoin(dir, name)
	}
	return filepath.Join(dir, name)
}

// toggleMods add a row to the rows chosen or take it out with a click, as
// lists do: Cmd on macOS, Ctrl elsewhere.
var toggleMods = func() ui.Modifiers {
	if runtime.GOOS == "darwin" {
		return ui.Super
	}
	return ui.Ctrl
}()

// deleteMods and deleteKey delete the entries chosen: Cmd+Backspace on
// macOS, as the system does, Delete elsewhere.
var deleteMods, deleteKey = func() (ui.Modifiers, ui.Key) {
	if runtime.GOOS == "darwin" {
		return ui.Super, ui.KeyBackspace
	}
	return 0, ui.KeyDelete
}()

// fileTable is one side's entries, several of which are chosen by clicks
// (with Shift or toggleMods), the keys or a drag over the rows. The name
// of a row chosen drags the entries chosen to the other side. A right
// click opens the menu of the entries chosen (fileEntries), or of the
// folder off the rows; a double click or Enter opens the entry. The table
// shows the columns its width has room for (tableColumns), whose headers
// sort the rows (resort). focus gives it the keys.
func (a *App) fileTable(cn *conn, remote bool, m locales.Messages, tok theme.Tokens) (focus func()) {
	fs := cn.fs
	sd := fs.side(remote)
	key := "ltable"
	if remote {
		key = "rtable"
	}
	always(sd.resort)
	var tb *ui.TableElement[sftpsvc.Entry, string]
	focus = func() { tb.Rows.Focus() }
	// first is the first row in view, which stays there as other columns
	// make the table anew.
	first := 0
	a.denseTable(fs, key, func(width, zoom func() float32) {
		type made struct {
			ids  []string
			zoom float32
		}
		anewValue(func() made {
			sd.cols = tableColumns(width(), zoom(), sd.columns.Get().Widths, sd.cols, remote)
			return made{sd.cols, zoom()}
		}, func(v made) {
			cols := make([]ui.TableColumn, len(v.ids))
			for i, id := range v.ids {
				cols[i] = ui.TableColumn{ID: id, Width: columnWidths[id] * v.zoom, Sortable: true}
				switch id {
				case colName:
					cols[i].Title = m.ColName()
				case colSize:
					cols[i].Title, cols[i].Align = m.ColSize(), style.End
				case colModified:
					cols[i].Title = m.ColModified()
				case colPerm:
					cols[i].Title = m.InfoPermissions()
				}
			}
			tb = ui.Table(val(func() []sftpsvc.Entry { return sd.entries }), func(e sftpsvc.Entry) string { return e.Name }, cols, cellOf(func(e sftpsvc.Entry, col int) {
				a.fileCell(cn, remote, e, v.ids[col], v.zoom, tok, m)
			}))
			tb.Rows.KeepAccent()
			tb.Select(bind(&sd.cursor)).SelectMany(sd.chosen).DragSelect().RoundRows().Sort(bind(&sd.sort)).Columns(sd.columns)
			tb.RowLabel(func(e sftpsvc.Entry) string { return e.Name })
			tb.OnActivate(partOf(func(e sftpsvc.Entry) { a.openEntry(cn, remote, e) }))
			tb.Style(style.Grow(1), style.Width(style.Fill))
			a.rowsMenu(tb.Element, tb.Rows.Element, tb.Rows.ContentHeight, sd.unchoose, func() { sd.refocus = true }, func() []menuEntry { return a.fileEntries(cn, remote, m) })
			a.fileKeys(cn, remote, tb.Rows.Element)
			if first > 0 {
				tb.Rows.ScrollTo(first, style.Start)
			}
			ui.OnCleanup(func() { first, _ = tb.Rows.Visible() })
			when(func() bool { return sd.scrollTo != "" }, func() {
				if i := slices.IndexFunc(sd.entries, func(e sftpsvc.Entry) bool { return e.Name == sd.scrollTo }); i >= 0 {
					tb.Rows.ScrollTo(i, style.Center)
				}
				sd.scrollTo = ""
			})
		})
	})
	when(func() bool { return sd.refocus && !a.contextOpen() }, func() {
		// The menu closed: the keys go back to the rows, unless a dialog
		// it opened takes them.
		sd.refocus = false
		if !fs.askOpen && !fs.delOpen && !fs.compressOpen && !fs.infoOpen && !fs.previewOpen && !fs.unsafeDstOpen && fs.compare == nil {
			focus()
		}
	})
	return focus
}

// denseTable is where a files pane lists rows, under key: dense, in the
// Footnote size, so that a pane shows many, both as large as the files
// zoom says, which the wheel and a pinch step. fn makes the rows, with
// the room they have and the zoom.
func (a *App) denseTable(fs *filesState, key string, fn func(width, zoom func() float32)) {
	c := ui.Current()
	zoom := func() float32 { return a.settings.FilesScale() }
	box := ui.Column().Key(key+":dense").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
	onWheel(box, a.filesZoomInput(fs))
	width := func() float32 { return box.Size().Get().Width }
	box.Children(func() {
		anew(zoom, func(z float32) {
			dense := theme.Dense(*c.Theme())
			dense.FontSize, dense.Spacing = dense.FontSize*z, dense.Spacing*z
			ui.Themed(dense).Style(style.Background(style.Transparent), style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(part(func() { fn(width, zoom) }))
		})
	})
}

// rowsMenu gives a list, el, whose rows are height high together in rows,
// a context menu: a right click off the rows chooses none, for the menu
// of what they are in; opened runs as the menu opens.
func (a *App) rowsMenu(el, rows ui.Element, height func() float32, none, opened func(), entries func() []menuEntry) {
	run := here()
	el.OnMenuPress(func(at ui.Point) {
		if y := at.Y - rows.Bounds().Y; y < 0 || y > height() {
			run(none)
			changes.Changed()
		}
	})
	a.contextMenu(el, entries, func() bool { opened(); return true })
}

// fileCell is the cell of e in a side's column id.
func (a *App) fileCell(cn *conn, remote bool, e sftpsvc.Entry, id string, zoom float32, tok theme.Tokens, m locales.Messages) {
	fs := cn.fs
	sd := fs.side(remote)
	on := func() bool { return sd.chosen.Has(e.Name) }
	muted := style.Dynamic(func() style.Attr {
		if on() {
			return style.TextColor(tok.AccentText) // readable on the choice
		}
		return style.TextColor(tok.TextMuted)
	})
	switch id {
	case colName:
		// Chosen, the name drags the rows chosen; pressed before, it
		// chooses its row, or drags a choice over the rows.
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
			anew(on, func(chosen bool) {
				name := ui.Row().Style(style.Gap(6), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
					fileImage(entryIcon(e), 14*zoom)
					ui.Text(e.Name).Style(style.SingleLine(true), style.Shrink(1))
				})
				if chosen {
					// Sooner than the rows take the press for a drag over them.
					name.DragStartDistance(2).DragFrom(func() any {
						return filesDrag{pane: cn.id, remote: remote, paths: sd.paths(remote, sd.picked())}
					})
				}
			})
		})
	case colSize:
		ui.Row().Style(style.Grow(1), style.Justify(style.End), style.Align(style.Center)).Children(func() {
			if !e.IsDir {
				ui.Text(humanSize(e.Size)).Style(muted, style.SingleLine(true))
			} else {
				a.dirSizeCell(cn, remote, e.Name, on, tok, m)
			}
		})
	case colModified:
		ui.Text(e.ModTime.Format("2006-01-02 15:04")).Style(muted, style.SingleLine(true), style.Grow(1))
	case colPerm:
		text := func() string { v, _ := a.permText(fs, remote, e, m); return v }
		detail := func() string { _, v := a.permText(fs, remote, e, m); return v }
		ui.Text(val(text)).Style(muted, style.SingleLine(true), style.Shrink(1), style.Grow(1)).Tooltip(val(detail))
	}
}

// The columns of a side's table, by ID.
const (
	colName     = "name"
	colSize     = "size"
	colModified = "modified"
	colPerm     = "perm"
)

// columnWidths are the widths of a side's columns at 100% zoom, but for
// the name's, which takes the room they leave: the permissions' fits
// "rwx (755/ubuntu)", a longer owner's name going into its tooltip.
var columnWidths = map[string]float32{colSize: 80, colModified: 130, colPerm: 130}

const (
	// nameLeast is how wide the names stay, at 100% zoom, before
	// another column shows beside them.
	nameLeast float32 = 120
	// columnSlack is how much of nameLeast a column shown takes before it
	// goes, so that a width at the edge does not show and hide it in turn.
	columnSlack float32 = 8
)

// tableColumns are the columns a side's table has room for at width w (0
// before it has shown): the name, then its size, when it was modified and
// its permissions, each as long as the names keep nameLeast beside the
// columns before it and itself. The columns are as wide as zoom makes
// them, or as the user dragged them narrower (widths, by ID); one in
// shown, the columns of the last frame, stays until the names keep
// columnSlack less. Windows has no permissions to show on the local side.
func tableColumns(w, zoom float32, widths map[string]float32, shown []string, remote bool) []string {
	ids := []string{colName}
	if w == 0 {
		return append(ids, colSize)
	}
	more := []string{colSize, colModified}
	if remote || runtime.GOOS != "windows" {
		more = append(more, colPerm)
	}
	used := nameLeast * zoom
	for _, id := range more {
		cw := columnWidths[id] * zoom
		if u, ok := widths[id]; ok && u > 0 && u < cw {
			cw = u
		}
		room := w
		if slices.Contains(shown, id) {
			room += columnSlack * zoom
		}
		if used+cw > room {
			break
		}
		used += cw
		ids = append(ids, id)
	}
	return ids
}

// permText is an entry's permissions as its table shows them, the
// owner's and in octal, with the owner's name: "rwx (755/ubuntu)"; and
// in full, with the owner and the group, for its tooltip.
func (a *App) permText(fs *filesState, remote bool, e sftpsvc.Entry, m locales.Messages) (text, detail string) {
	perm := e.Mode.Perm()
	text = perm.String()[1:4] + " (" + fmt.Sprintf("%03o", uint32(perm))
	if !e.IDs {
		return text + ")", e.Mode.String()
	}
	user, group := strconv.FormatUint(uint64(e.UID), 10), strconv.FormatUint(uint64(e.GID), 10)
	switch {
	case !remote:
		user, group = sftpsvc.LocalUser(e.UID), sftpsvc.LocalGroup(e.GID)
	case fs.names != nil:
		if n, ok := fs.names.users[e.UID]; ok {
			user = n
		}
		if n, ok := fs.names.groups[e.GID]; ok {
			group = n
		}
	}
	// The server's names, shown so that they cannot break the line.
	user, group = shownName(user), shownName(group)
	return text + "/" + user + ")", m.PermDetail(e.Mode.String(), user, group)
}

// dirSizeCell is a folder's size in its row: a link that calculates it,
// a spinner while it does, then the size.
func (a *App) dirSizeCell(cn *conn, remote bool, name string, on func() bool, tok theme.Tokens, m locales.Messages) {
	sd := cn.fs.side(remote)
	fg := func() style.Color {
		if on() {
			return tok.AccentText
		}
		return tok.Accent
	}
	type made struct{ there, counting bool }
	anew(func() made {
		d := sd.sizes[name]
		return made{d != nil, d != nil && d.counting}
	}, func(v made) {
		switch {
		case !v.there:
			label := m.CalculateSizeHint(shownName(name))
			b := ui.ButtonBase().Key("calc:" + name).Label(label).Tooltip(label)
			over := hoverOf(b)
			off := func() bool { return remote && cn.fs.remote.client == nil }
			b.Disabled(val(off)).Style(style.Padding(0, 4), style.Radius(theme.RadiusSmall), style.Dynamic(val(func() style.Attr {
				st := style.Of()
				if off() {
					return st
				}
				st = style.Cursor(style.CursorPointer)
				if over() {
					st = style.Of(st, style.Background(fg().Alpha(0.12)))
				}
				return st
			}))).Children(func() {
				ui.Text(m.CalculateSize()).Style(style.FontSize(theme.Footnote), style.SingleLine(true), style.Dynamic(func() style.Attr { return style.TextColor(fg()) }))
			})
			b.OnClick(part(func() { a.calcSize(cn, remote, name) }))
		case v.counting:
			ui.Spinner().Label(m.CalculatingSize(shownName(name))).Style(style.Dynamic(func() style.Attr { return style.TextColor(fg()) }))
		default:
			ui.Text(val(func() string {
				if d := sd.sizes[name]; d != nil {
					return humanSize(d.size)
				}
				return ""
			})).Style(style.SingleLine(true), style.Dynamic(func() style.Attr {
				if on() {
					return style.TextColor(tok.AccentText)
				}
				return style.TextColor(tok.TextMuted)
			}))
		}
	})
}

// calcSize calculates the size of the folder name, in a side's folder.
func (a *App) calcSize(cn *conn, remote bool, name string) {
	fs := cn.fs
	sd := fs.side(remote)
	sc := fs.remote.client
	if remote && sc == nil {
		return
	}
	p := sidePath(remote, sd.dir, name)
	ctx, cancel := context.WithCancel(context.Background())
	d := &dirSize{counting: true, cancel: cancel}
	if sd.sizes == nil {
		sd.sizes = map[string]*dirSize{}
	}
	sd.sizes[name] = d
	go func() {
		defer cancel()
		var size int64
		var err error
		if remote {
			size, _, err = sc.DirSize(ctx, p)
		} else {
			size, _, err = sftpsvc.LocalDirSize(ctx, p)
		}
		a.post(func() {
			if sd.sizes[name] != d {
				return // gone from the folder, or the folder left
			}
			if err != nil {
				delete(sd.sizes, name)
				return
			}
			d.size, d.counting = size, false
		})
	}()
}

// fileKeys are the keys of a side's table while it has the focus: Delete
// (Cmd+Backspace on macOS), Cmd+I (Ctrl+I elsewhere) for the entries'
// information, Space to preview an image, F2 to rename, Cmd+C and Cmd+V
// (Ctrl elsewhere) to copy entries and paste them, as a file list does,
// Escape to choose none and Shift+F10 for the menu.
func (a *App) fileKeys(cn *conn, remote bool, tb ui.Element) {
	fs := cn.fs
	sd := fs.side(remote)
	onKeys(tb, func(ev inputEvent) bool {
		is := func(mods ui.Modifiers, key ui.Key) bool { return ev.Mods == mods && ev.Key == key }
		es := sd.picked()
		switch {
		case is(toggleMods, ui.KeyV) && a.canPaste(cn, remote):
			a.paste(cn, remote)
		case len(es) == 0:
			return false
		case is(deleteMods, deleteKey) || is(0, ui.KeyDelete):
			a.askDelete(cn, remote, es)
		case is(toggleMods, ui.KeyI):
			a.openInfo(cn, remote, es)
		case len(es) == 1 && isImage(es[0]) && is(0, ui.KeySpace):
			a.openPreview(cn, remote, es[0].Name)
		case len(es) == 1 && is(0, ui.KeyF2):
			fs.ask, fs.askOpen = &nameAsk{kind: askRename, remote: remote, path: sidePath(remote, sd.dir, es[0].Name), value: es[0].Name}, true
		case is(toggleMods, ui.KeyC):
			a.copyEntries(cn, remote, sd.paths(remote, es))
		case is(0, ui.KeyEscape):
			sd.chosen.Clear()
		default:
			return false
		}
		return true
	})
}

// sideHeader is the title row of one side of a files pane, under key: an
// icon, the side's name and its actions, as many as fit (actionBar). The
// folder shows in the breadcrumbs below.
func (a *App) sideHeader(key string, tok theme.Tokens, ic *icons.Icon, title string, acts func() []barAction, m locales.Messages) {
	row := ui.Row().Key(key).Style(style.Gap(6), style.Height(24), style.Padding(0, 2, 0, 4), style.Align(style.Center))
	reserve := 4 + 2 + 18 + 6 + titleRoom(title) + 6
	row.Children(func() {
		softTile(ic, tok.Accent, 18)
		ui.Text(title).Style(style.FontWeight(600), style.FontSize(theme.Footnote), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
		ui.Spacer()
		a.actionBar(key, func() float32 { return row.Size().Get().Width }, func() float32 { return reserve }, 6, acts, nil, m)
	})
}

// filesCrumbsMin is the room a files pane's breadcrumbs keep beside the
// remote side's actions.
const filesCrumbsMin = 120

// filesBody is a files pane below its header: the server's files, with
// this computer's beside them (stacked when the pane is narrow) while the
// pane shows both (Settings.FilesDual), then the pane's transfers.
func (a *App) filesBody(t *layout.Tab, n *layout.Node, cn *conn, width func() float32, tok theme.Tokens, m locales.Messages) {
	c := ui.Current()
	anew(func() *filesState { return cn.fs }, func(fs *filesState) {
		dual := func() bool { return a.settings.FilesDual }
		when(func() bool { return dual() && !fs.local.loaded }, func() {
			a.listLocalFirst(cn)
		})
		always(func() {
			a.ensureSFTP(cn)
			a.refreshForTransfers(cn)
		})
		l, s := &fs.local, &fs.remote
		stacked := func() bool { return width() > 0 && width() < 620 }
		body := ui.Column().Key("files").Style(style.Grow(1), style.Width(style.Fill), style.Padding(8), style.Gap(8))
		body.Children(func() {
			a.unfinishedView(cn, tok, m)
			a.noReportView(t, cn, tok, m)
			a.planningView(cn, tok, m)
			show(func() bool {
				work := cn.fs.working
				return work != nil && work.deletion != nil
			}, func() {
				anew(func() *fileWork { return cn.fs.working }, func(work *fileWork) {
					work.deletion.view(tok, m)
				})
			}, func() {
				a.workingView(cn, tok, m)
			})
			a.skippedView(cn, tok, m)
			a.uploadSkippedView(cn, tok, m)
			// Each side keeps clear of the line the sides are resized by.
			gap := func(first bool) (top, right, bottom, left float32) {
				switch {
				case !dual():
					return 0, 0, 0, 0
				case stacked() && first:
					return 0, 0, 5, 0
				case stacked():
					return 5, 0, 0, 0
				case first:
					return 0, 5, 0, 0
				}
				return 0, 0, 0, 5
			}
			// sideCard is a side's card: its header, the breadcrumbs of its
			// folder and its rows, kept inside its rounded edge.
			sideCard := func(key string) ui.Element {
				return ui.Column().Key(key).Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(2), style.Padding(4, 6, 6, 6), style.Radius(theme.RadiusCard-2), style.BorderWidth(1), style.BorderColor(tok.Line), style.Overflow(style.Clip))
			}
			localPane := func() {
				ui.Box().Key("lpad").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(gap(true))).Children(func() {
					local := sideCard("local").ObserveInput(func(ui.InputEvent) { fs.localActive = true })
					local.Children(func() {
						picked := func() []sftpsvc.Entry { return l.picked() }
						a.sideHeader("lhead:"+strconv.Itoa(cn.id), tok, icons.LocalDisk, m.Local(), func() []barAction {
							return []barAction{
								{Key: "lup", Button: IconButton{Icon: icons.GoUp, Label: m.LocalUp(), Disabled: l.drivesView, Size: Tiny},
									Do: func() { a.localUp(l) }},
								{Key: "lrefresh", Button: IconButton{Icon: icons.Refresh, Label: m.LocalRefresh(), Size: Tiny},
									Do: func() { a.refreshLocal(l) }},
								{Key: "lsearch", Button: IconButton{Icon: icons.Search, Label: m.SearchLocalFiles(), Active: !l.drivesView && l.search != nil, Toggle: true, Disabled: l.drivesView, Size: Tiny},
									Do: func() {
										if !l.drivesView {
											l.toggleSearch()
										}
									}},
								a.hiddenAction("lhidden", false, m),
								{Key: "compare", Button: IconButton{Icon: icons.Forward, Label: m.CompareDirs(), Disabled: !a.canCompare(cn), Size: Tiny},
									Do: func() { a.compareDirs(cn) }},
								{Key: "lmkdir", Button: IconButton{Icon: icons.NewFolder, Label: m.LocalNewFolder(), Disabled: l.drivesView, Size: Tiny},
									Do: func() {
										if !l.drivesView {
											fs.ask, fs.askOpen = &nameAsk{kind: askMkdir}, true
										}
									}},
								{Key: "upload", Button: IconButton{Icon: icons.Upload, Label: m.UploadSelected(), Disabled: s.client == nil || l.drivesView || len(picked()) == 0, Size: Tiny},
									Do: func() {
										if !l.drivesView {
											a.Upload(cn, l.paths(false, picked()), s.dir)
										}
									}},
							}
						}, m)
						a.crumbsBar(cn, false, tok, m)
						anew(func() int {
							switch {
							case l.drivesView:
								return 1
							case l.search != nil:
								return 2
							default:
								return 3
							}
						}, func(v int) {
							switch v {
							case 1: // l.drivesView
								a.driveTable(cn, m, tok)
							case 2: // l.search != nil
								a.searchView(cn, false, tok, m)
							case 3: //
								a.fileTable(cn, false, m, tok)
							}
						})
						show(func() bool { return l.err != "" }, func() {
							ui.Text(val(func() string { return securityText(m, l.err) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
						})
					})
					// remote rows download here, from this pane or another files
					// pane (on its own connection, in its own queue)
					drops(local, tok, func(d filesDrag) bool { return d.remote && !l.drivesView && l.dir != "" }, func(d filesDrag) {
						if src := a.conns[d.pane]; src != nil && src.fs != nil {
							a.Download(src, d.paths, l.dir)
						}
					})
				})
			}
			// remoteActions are the remote side's actions: in its header
			// beside the local side, else in one row with its breadcrumbs.
			remoteActions := func() []barAction {
				var acts []barAction
				if s.opening {
					acts = append(acts, barAction{Key: "ropening", Show: func() ui.Element {
						return ui.Spinner()
					}})
				}
				picked := s.picked()
				off := s.client == nil
				acts = append(acts,
					barAction{Key: "rup", Button: IconButton{Icon: icons.GoUp, Label: m.RemoteUp(), Disabled: off, Size: Tiny}, Do: func() {
						if s.dir != "" {
							a.goTo(cn, true, sftpsvc.RemoteParent(s.dir))
						}
					}},
					barAction{Key: "rrefresh", Button: IconButton{Icon: icons.Refresh, Label: m.RemoteRefresh(), Disabled: off && s.openErr == nil, Size: Tiny},
						Do: func() { a.listAgain(cn, true) }},
					barAction{Key: "rsearch", Button: IconButton{Icon: icons.Search, Label: m.SearchRemoteFiles(), Active: s.search != nil, Toggle: true, Disabled: off, Size: Tiny},
						Do: s.toggleSearch},
					a.hiddenAction("rhidden", true, m),
					barAction{Key: "rmkdir", Button: IconButton{Icon: icons.NewFolder, Label: m.RemoteNewFolder(), Disabled: off, Size: Tiny},
						Do: func() { fs.ask, fs.askOpen = &nameAsk{kind: askMkdir, remote: true}, true }})
				if !dual() {
					acts = append(acts,
						barAction{Key: "rupfiles", Button: IconButton{Icon: icons.Upload, Label: m.UploadFiles(), Disabled: off || a.p.PickFiles == nil, Size: Tiny},
							Do: func() { a.pickUpload(cn, s.dir, false, m) }},
						barAction{Key: "rupfolder", Button: IconButton{Icon: icons.UploadFolder, Label: m.UploadFolder(), Disabled: off || a.p.PickFolder == nil, Size: Tiny},
							Do: func() { a.pickUpload(cn, s.dir, true, m) }})
				}
				label := m.DownloadSelected()
				if !dual() || l.drivesView {
					label = m.DownloadTo()
				}
				return append(acts, barAction{Key: "download", Button: IconButton{Icon: icons.Download, Label: label, Disabled: off || len(picked) == 0, Size: Tiny},
					Do: func() { a.downloadTo(cn, s.paths(true, picked), m) }})
			}
			remotePane := func() {
				ui.Box().Key("rpad").Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(gap(false))).Children(func() {
					remote := sideCard("remote").ObserveInput(func(ui.InputEvent) { fs.localActive = false })
					remote.Children(func() {
						show(dual, func() {
							show(func() bool {
								name := cn.containerName()
								return name != ""
							}, func() {
								name := func() string { return cn.containerName() }
								anew(func() string { return a.pv(name()) }, func(v string) {
									a.sideHeader("rhead:"+strconv.Itoa(cn.id), tok, icons.Docker, v, remoteActions, m)
								})
							}, func() {
								a.sideHeader("rhead:"+strconv.Itoa(cn.id), tok, icons.Host, m.Remote(), remoteActions, m)
							})
						}, func() {
							// The breadcrumbs keep room for a few folders.
							bar := ui.Row().Key("rbar").Style(style.Gap(2), style.MinHeight(24), style.NoShrink(true), style.Width(style.Fill), style.Align(style.Center))
							bar.Children(func() {
								show(func() bool {
									name := cn.containerName()
									return name != ""
								}, func() {
									name := func() string { return cn.containerName() }
									anew(func() string { return a.pv(name()) }, func(v string) {
										containerBadge(m, tok, v)
									})
								})
								ui.Row().Key("rcrumbsbox").Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
									show(func() bool { return s.client != nil }, func() {
										a.crumbsBar(cn, true, tok, m)
									})
								})
								reserve := func() float32 {
									reserve := float32(filesCrumbsMin + 2)
									if name := cn.containerName(); name != "" {
										reserve += containerBadgeWidth(a.pv(name)) + 2
									}
									return reserve
								}
								a.actionBar("rbar:"+strconv.Itoa(cn.id), func() float32 { return bar.Size().Get().Width }, reserve, 2, remoteActions, nil, m)
							})
						})
						show(func() bool { return s.client == nil }, func() {
							ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								show(func() bool { return s.opening || cn.s.Status().State != session.Connected }, func() {
									ui.Text(val(func() string { return a.pv(a.statusText(m, cn.host, cn.s.Status(), c.Now())) })).Style(style.TextColor(tok.TextMuted))
								})
								show(func() bool { return session.Classify(cn.s.Status().Err) == session.KindHostChanged }, func() {
									IconButton{Icon: icons.HostKey, Label: m.HostKeyReview()}.Show(func() {
										a.reviewHostKey(cn)
									})
								})
								show(func() bool { return s.openErr != nil }, func() {
									// A container that cannot be opened says why, and
									// opens again from here once it can.
									msg := func() string { v, _ := a.containerFilesText(cn, m, s.openErr); return v }
									detail := func() string { _, v := a.containerFilesText(cn, m, s.openErr); return v }
									ui.Text(val(msg)).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
									show(func() bool { return detail() != "" }, func() {
										ui.Text(val(detail)).Style(style.TextColor(tok.TextMuted), style.FontSize(theme.Caption))
									})
									IconButton{Icon: icons.Refresh, Label: m.RemoteRefresh()}.Show(func() {
										a.listAgain(cn, true)
									})
								}, func() {
									show(func() bool { return s.err != "" }, func() {
										ui.Text(val(func() string { return a.pv(m.ErrGeneric(securityText(m, s.err))) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
									})
								})
								show(func() bool { return s.sudoHeld }, func() {
									a.sudoHeldActions(cn, m)
								})
							})
							when(func() bool { return s.search != nil && s.search.running }, func() {
								s.search.stop() // it goes on once connected again
							})
						}, func() {
							show(dual, func() {
								a.crumbsBar(cn, true, tok, m)
							})
							show(func() bool { return s.search != nil }, func() {
								a.searchView(cn, true, tok, m)
							}, func() {
								focus := a.fileTable(cn, true, m, tok)
								when(func() bool { return a.focusReq == cn.id && a.page == pageWorkspace }, func() {
									focus()
									fs.localActive = false
									a.focusReq = 0
								})
								show(func() bool { return len(s.entries) == 0 }, func() {
									ui.Text(m.Empty()).Style(style.TextColor(tok.TextMuted), style.FontSize(theme.Footnote))
								})
							})
							show(func() bool { return s.err != "" && cn.containerName() != "" }, func() {
								msg := func() string { v, _ := a.containerFilesText(cn, m, errors.New(s.err)); return v }
								detail := func() string { _, v := a.containerFilesText(cn, m, errors.New(s.err)); return v }
								ui.Text(val(msg)).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
								show(func() bool { return detail() != "" }, func() {
									ui.Text(val(detail)).Style(style.TextColor(tok.TextMuted), style.FontSize(theme.Caption))
								})
							}, func() {
								show(func() bool { return s.err != "" }, func() {
									ui.Text(val(func() string { return m.ErrGeneric(securityText(m, s.err)) })).Style(style.TextColor(tok.Danger), style.FontSize(theme.Footnote))
								})
							})
						})
					})
					fileDrops(remote, tok, func(files []string) { a.Upload(cn, files, s.dir) })
					// local rows upload here, from this pane or another one: the
					// local disk is the same for all. Remote rows of another pane
					// copy here from their server (Relay); this pane's own rows
					// dropped back on it are left alone.
					drops(remote, tok, func(d filesDrag) bool { return !d.remote || d.pane != cn.id }, func(d filesDrag) {
						if !d.remote {
							a.Upload(cn, d.paths, s.dir)
						} else if src := a.conns[d.pane]; src != nil && src.fs != nil {
							a.Relay(src, cn, d.paths, s.dir)
						}
					})
				})
			}
			anew(func() int {
				switch {
				case !dual():
					return 1
				case stacked():
					return 2
				default:
					return 3
				}
			}, func(v int) {
				switch v {
				case 1: // !dual()
					ui.Column().Key("single").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(remotePane)
				case 2: // stacked
					ui.SplitVerticalPercent(bind(&a.filesSplit), localPane, remotePane).Key("stacked").Style(style.Grow(1), style.Width(style.Fill))
				case 3: //
					ui.SplitPercent(bind(&a.filesSplit), localPane, remotePane).Key("sides").Style(style.Grow(1), style.Width(style.Fill))
				}
			})
		})
		always(func() {
			if dual() {
				a.saveFilesSplit()
			}
		})
		when(func() bool { return body.FocusWithin() && t.Focus != n.ID }, func() {
			t.Focus = n.ID
		})
		a.askView(cn, m)
		a.deleteView(cn, m)
		a.unsafeDstView(cn, m)
		a.conflictView(cn, m)
		a.compareView(cn, m)
		a.openAskView(cn, m)
		a.withView(cn, tok, m)
		a.extViews(cn, tok, m)
		a.snippetView(cn, tok, m)
		a.transfersSheet(cn, tok, m)
		a.infoView(cn, tok, m)
		a.compressView(cn, tok, m)
		a.previewView(cn, tok, m)
	})
}

// splitRest is how long the files panes' split rests before it is saved.
const splitRest = 500 * time.Millisecond

// saveFilesSplit saves the files panes' split once it rests where it was
// dragged to, kept between 10 and 90 percent.
func (a *App) saveFilesSplit() {
	c := ui.Current()
	a.filesSplit = min(max(a.filesSplit, 10), 90)
	if a.filesSplit == a.settings.FilesSplit {
		return
	}
	if a.filesSplit != a.splitSeen {
		a.splitSeen, a.splitAt = a.filesSplit, c.Now()
	}
	if wait := splitRest - c.Now().Sub(a.splitAt); wait > 0 {
		a.wake(wait)
		return
	}
	st := a.settings
	st.FilesSplit = a.filesSplit
	a.ApplySettings(st)
}

// toggleDual shows this computer's files in the files panes beside the
// server's, or no longer, for every pane and the next ones.
func (a *App) toggleDual() {
	st := a.settings
	st.FilesDual = !st.FilesDual
	a.ApplySettings(st)
}

// showsHidden reports whether the remote, or the local, side of the files
// panes shows its hidden files (settings.HideHiddenRemote, HideHiddenLocal).
func (a *App) showsHidden(remote bool) bool {
	if remote {
		return !a.settings.HideHiddenRemote
	}
	return !a.settings.HideHiddenLocal
}

// toggleHidden shows the hidden files of the remote, or the local, side
// of every files pane and the next ones, or no longer; the other side
// stays as it is.
func (a *App) toggleHidden(remote bool) {
	st := a.settings
	if remote {
		st.HideHiddenRemote = !st.HideHiddenRemote
	} else {
		st.HideHiddenLocal = !st.HideHiddenLocal
	}
	if err := a.ApplySettings(st); err != nil {
		a.toastError(err.Error())
	}
}

// toggleHiddenHere is the shortcut's toggleHidden: of the side of the
// focused files pane its input last went to (the remote side while the
// pane shows no local one), said in a toast, since the other side keeps
// its own. With no files pane focused it does nothing.
func (a *App) toggleHiddenHere() {
	cn := a.focused()
	if a.page != pageWorkspace || cn == nil || cn.kind != layout.Files || cn.fs == nil {
		return
	}
	remote := !(a.settings.FilesDual && cn.fs.localActive)
	a.toggleHidden(remote)
	shown := a.showsHidden(remote)
	a.toast(func(m locales.Messages) ui.Toast {
		t := m.HiddenRemoteHidden()
		switch {
		case remote && shown:
			t = m.HiddenRemoteShown()
		case !remote && shown:
			t = m.HiddenLocalShown()
		case !remote:
			t = m.HiddenLocalHidden()
		}
		return ui.Toast{ID: "hiddenfiles", Title: t}
	})
}

// hiddenLabel names the switch of a side's hidden files.
func hiddenLabel(m locales.Messages, remote bool) string {
	if remote {
		return m.ShowHiddenRemote()
	}
	return m.ShowHiddenLocal()
}

// hiddenAction is the button of a files pane's remote, or local, side for
// its hidden files (toggleHidden).
func (a *App) hiddenAction(key string, remote bool, m locales.Messages) barAction {
	return barAction{Key: key, Button: IconButton{Icon: icons.ShowHidden, Label: hiddenLabel(m, remote), Active: a.showsHidden(remote), Toggle: true, Size: Tiny},
		Do: func() { a.toggleHidden(remote) }}
}

// pickUpload asks for files, or a folder, to upload into the remote
// folder dir of a files pane or an editor window.
func (a *App) pickUpload(cn *conn, dir string, folder bool, m locales.Messages) {
	id := cn.id
	title := m.ChooseUploadFiles()
	if folder {
		title = m.ChooseUploadFolder()
	}
	go func() {
		var paths []string
		var err error
		if folder {
			var p string
			if p, err = a.p.PickFolder(title, ""); p != "" {
				paths = []string{p}
			}
		} else {
			paths, err = a.p.PickFiles(title)
		}
		a.post(func() {
			cn := a.conns[id]
			if cn == nil || cn.fs == nil {
				return
			}
			if err != nil {
				a.filesErr(cn, true, err)
				return
			}
			a.Upload(cn, paths, dir)
		})
	}()
}

// downloadTo downloads remote paths of a files pane: into the local
// folder it shows beside them, else into a folder asked for.
func (a *App) downloadTo(cn *conn, paths []string, m locales.Messages) {
	if len(paths) == 0 {
		return
	}
	if a.settings.FilesDual && !cn.fs.local.drivesView && cn.fs.local.dir != "" {
		a.Download(cn, paths, cn.fs.local.dir)
		return
	}
	if a.p.PickFolder == nil {
		return
	}
	id, title, start := cn.id, m.ChooseDownloadFolder(), a.downloadsDir()
	go func() {
		dir, err := a.p.PickFolder(title, start)
		a.post(func() {
			cn := a.conns[id]
			if cn == nil || cn.fs == nil {
				return
			}
			if err != nil {
				a.filesErr(cn, false, err)
				return
			}
			a.Download(cn, paths, dir)
		})
	}()
}

// localHome is the base for host-relative local paths.
func (a *App) localHome() string {
	if a.p.HomeDir != "" {
		return a.p.HomeDir
	}
	dir, _ := os.UserHomeDir()
	return dir
}

// selected is the entry of row sel of es, if any.
func selected(sel int, es []sftpsvc.Entry) (sftpsvc.Entry, bool) {
	if sel < 0 || sel >= len(es) {
		return sftpsvc.Entry{}, false
	}
	return es[sel], true
}

// refreshForTransfers lists the sides again as transfers finish: once
// all are, else at most every second.
func (a *App) refreshForTransfers(cn *conn) {
	c := ui.Current()
	fs := cn.fs
	done, active := 0, 0
	for _, t := range fs.transfers.List() {
		switch {
		case t.State == sftpsvc.Done:
			done++
		case t.Active():
			active++
		}
	}
	if done < fs.done {
		fs.done = done // cleared
	}
	if done == fs.done {
		return
	}
	if active == 0 || c.Now().Sub(fs.refreshed) >= time.Second {
		fs.done, fs.refreshed = done, c.Now()
		a.refreshSides(cn)
		return
	}
	a.wake(time.Second)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
