package main

import (
	"os"
	"strings"
)

// shortener compresses folder paths for display. It learns what is "common"
// from the folder list itself: directory names that show up in many paths
// (mnt, c, local, git, projects…) and name tokens that repeat across folder
// names (Acme, Workspace, Development…). The last folder name is kept longest.
type shortener struct {
	home      string
	segFreq   map[string]int // how many paths contain a given parent dir name
	tokFreq   map[string]int // how many folder names contain a given token
	alwaysCut int            // parent dirs at or above this count are always hidden
}

func newShortener(folders []Folder) *shortener {
	home, _ := os.UserHomeDir()
	s := &shortener{home: home, segFreq: map[string]int{}, tokFreq: map[string]int{}}
	for _, f := range folders {
		segs := s.split(f.Path)
		if len(segs) == 0 {
			continue
		}
		seen := map[string]bool{}
		for _, p := range segs[:len(segs)-1] {
			if !seen[p] {
				seen[p] = true
				s.segFreq[p]++
			}
		}
		seenT := map[string]bool{}
		for _, seg := range segs {
			for _, t := range tokens(seg) {
				lt := strings.ToLower(t)
				if !seenT[lt] {
					seenT[lt] = true
					s.tokFreq[lt]++
				}
			}
		}
	}
	s.alwaysCut = len(folders) * 2 / 5 // in 40%+ of paths: pure noise
	if s.alwaysCut < 3 {
		s.alwaysCut = 3
	}
	return s
}

func (s *shortener) split(p string) []string {
	if s.home != "" && (p == s.home || strings.HasPrefix(p, s.home+"/")) {
		p = "~" + strings.TrimPrefix(p, s.home)
	}
	var out []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

func tokens(seg string) []string {
	return strings.FieldsFunc(seg, func(r rune) bool { return r == '.' || r == '_' || r == '-' })
}

// Display renders path p in at most w columns.
func (s *shortener) Display(p string, w int) string {
	segs := s.split(p)
	if len(segs) == 0 {
		return truncate(p, w)
	}
	last := segs[len(segs)-1]

	// 1. hide noise parents (mnt, c, local); "~" is short and informative, keep it
	var parents []string
	for _, seg := range segs[:len(segs)-1] {
		if seg != "~" && s.segFreq[seg] >= s.alwaysCut {
			continue
		}
		parents = append(parents, seg)
	}
	join := func(ps []string, dropped bool) string {
		out := strings.Join(append(append([]string{}, ps...), last), "/")
		if dropped && len(ps) > 0 {
			return "…/" + out
		}
		return out
	}
	if out := join(parents, false); runeLen(out) <= w {
		return out
	}

	// 2. drop the most common remaining parents first (git, projects, csharp…)
	for len(parents) > 0 {
		mi := 0
		for i, seg := range parents {
			if s.segFreq[seg] > s.segFreq[parents[mi]] {
				mi = i
			}
		}
		parents = append(parents[:mi:mi], parents[mi+1:]...)
		if out := join(parents, true); runeLen(out) <= w {
			return out
		}
	}

	// 3. the last folder name alone is too long: drop its most common tokens
	// (Acme, Workspace, Development…) one at a time, keeping the rarest ones
	if runeLen(last) <= w {
		return last
	}
	parts := splitKeep(last)
	for {
		// drop the most common token, never the rarest remaining one
		mi, n := -1, 0
		for i, pt := range parts {
			if pt.tok != "" {
				n++
				if mi < 0 || s.tokFreq[strings.ToLower(pt.tok)] > s.tokFreq[strings.ToLower(parts[mi].tok)] {
					mi = i
				}
			}
		}
		if n <= 1 || s.tokFreq[strings.ToLower(parts[mi].tok)] < 2 {
			break
		}
		parts[mi].tok, parts[mi].dropped = "", true
		if out := renderParts(parts); runeLen(out) <= w {
			return out
		}
	}
	return middleTruncate(renderParts(parts), w)
}

type part struct {
	tok, sep string // token and the separator that follows it
	dropped  bool
}

func splitKeep(seg string) []part {
	var out []part
	cur := ""
	for _, r := range seg {
		if r == '.' || r == '_' || r == '-' {
			out = append(out, part{tok: cur, sep: string(r)})
			cur = ""
			continue
		}
		cur += string(r)
	}
	return append(out, part{tok: cur})
}

// renderParts joins kept tokens with their original separators; a run of
// dropped tokens becomes a single "…".
func renderParts(parts []part) string {
	var b strings.Builder
	gap := false
	var kept []part
	for _, p := range parts {
		if p.dropped {
			gap = true
			continue
		}
		if gap {
			if len(kept) > 0 {
				b.WriteString(kept[len(kept)-1].sep)
			}
			b.WriteString("…")
			gap = false
		} else if len(kept) > 0 {
			b.WriteString(kept[len(kept)-1].sep)
		}
		b.WriteString(p.tok)
		kept = append(kept, p)
	}
	return b.String() // trailing dropped tokens (Workspace…) just vanish
}

func runeLen(s string) int { return len([]rune(s)) }
