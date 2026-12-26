package app

// A provider counts one completion, including its output. Only ACP reports
// the current window itself. Without either, count the visible conversation
// once, not the duplicate (and potentially trimmed) model history as well.
func (a *App) aiContextTokens(c *conn) (used, size int, reported bool) {
	s := c.ai
	if s.agent == "builtin" {
		if p := a.paneProvider(c); p != nil {
			d := p.ModelDefaults[paneModel(c, p)]
			size = d.Manual.Limit.Context
			if size == 0 && d.Source != nil {
				size = d.Source.Limit.Context
			}
		}
		if s.lastTotal > 0 {
			return s.lastTotal, size, true
		}
	} else if r := s.acp; r != nil && r.ctxSize > 0 {
		return r.ctxUsed, r.ctxSize, true
	}
	return s.estimate.tokens(s.items), size, false
}

// The timeline grows by new items or additional text on the last item.
// Keep the byte position in that item so repeated reads cost no scan.
// Reset the cursor when items are removed or an interruption is resolved.
type aiTextEstimate struct {
	index, offset int
	quarters      int
}

func (e *aiTextEstimate) tokens(items []aiItem) int {
	if e.index >= len(items) || e.offset > len(items[e.index].text) {
		*e = aiTextEstimate{}
	}
	for e.index < len(items) {
		it := &items[e.index]
		if !it.hidden && (it.kind == "user" || it.kind == "text") {
			e.quarters += aiTokenQuarters(it.text[e.offset:])
		}
		if e.index == len(items)-1 {
			e.offset = len(it.text)
			break
		}
		e.index++
		e.offset = 0
	}
	return (e.quarters + 3) / 4
}

// Estimate one token per four ASCII characters or one non-ASCII rune.
func aiTokenQuarters(text string) int {
	n := 0
	for _, r := range text {
		if r < 0x80 {
			n++
		} else {
			n += 4
		}
	}
	return n
}
