package app

import (
	"strconv"
	"strings"

	"github.com/Licoy/sshyard/internal/assets"
	"github.com/Licoy/sshyard/internal/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// hostChoiceList keeps the same names across searches, favorites and
// selected hops. Only the IDs go into a select or a saved draft.
type hostChoiceList struct {
	store   *assets.Store
	rev     uint64
	privacy bool
	names   map[string]string
	ssh     []string
}

// hostChoices returns display names by ID and the SSH IDs in store order.
// Both are shared until the store or privacy mode changes.
func (a *App) hostChoices() (map[string]string, []string) {
	v := &a.hostOptions
	rev := a.store.Rev()
	if v.store == a.store && v.rev == rev && v.privacy == a.settings.Privacy {
		return v.names, v.ssh
	}
	hosts := a.store.List()
	names := make(map[string]string, len(hosts))
	count := make(map[string]int, len(hosts))
	var ssh []string
	for _, h := range hosts {
		name := h.Label()
		if h.Group != "" {
			name = h.Group + " / " + name
		}
		name = a.pv(name)
		names[h.ID] = name
		count[name]++
		if h.SSH() {
			ssh = append(ssh, h.ID)
		}
	}
	// A target usually separates namesakes. Identical targets and masked
	// addresses can still coincide, so number those in store order.
	used := make(map[string]int)
	for _, h := range hosts {
		name := names[h.ID]
		if count[name] == 1 {
			continue
		}
		base := name + " · " + a.pv(h.Target())
		name = base
		for count[name] > 0 || used[name] > 0 {
			used[base]++
			name = base + " #" + strconv.Itoa(used[base])
		}
		used[name] = 1
		names[h.ID] = name
	}
	*v = hostChoiceList{store: a.store, rev: rev, privacy: a.settings.Privacy, names: names, ssh: ssh}
	return names, ssh
}

// hostLabel is a saved host's full name, or its ID if it is gone.
func (a *App) hostLabel(id string) string {
	names, _ := a.hostChoices()
	if name, ok := names[id]; ok {
		return name
	}
	return id
}

// The sidebar and tray already show a group heading outside Favorites.
func (a *App) hostRowLabel(h assets.Host, favorite bool) string {
	label := a.hostLabel(h.ID)
	if !favorite && h.Group != "" {
		return strings.TrimPrefix(label, a.pv(h.Group)+" / ")
	}
	return label
}

func (a *App) hostSelectContent(empty string) func(string) {
	return func(id string) {
		label := empty
		if id != "" {
			label = a.hostLabel(id)
		}
		ui.Text(label).Style(s.FontSize(theme.Body), s.TextColor(currentTokens().Text), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
	}
}
