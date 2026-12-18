package cli

// Escaper watches what is typed in a terminal session for the local escape sequence, as ssh does: a
// "~" at the start of a line followed by "." ends the session, and "~~" sends one "~". Everything
// else passes through as typed.
type Escaper struct {
	started   bool // false until the first byte, which counts as the start of a line
	lineStart bool
	pending   bool // a "~" at the start of a line is held back until the next byte says what it means
}

// feed returns what to send on and whether the person asked to disconnect.
func (e *Escaper) Feed(in []byte) (out []byte, disconnect bool) {
	if !e.started {
		e.started, e.lineStart = true, true
	}
	out = make([]byte, 0, len(in)+1)
	for _, b := range in {
		if e.pending {
			e.pending = false
			switch b {
			case '.':
				return out, true
			case '~':
				out = append(out, '~')
				e.lineStart = false
				continue
			default:
				out = append(out, '~')
			}
		}
		if e.lineStart && b == '~' {
			e.pending = true
			continue
		}
		out = append(out, b)
		e.lineStart = b == '\r' || b == '\n'
	}
	return out, false
}
