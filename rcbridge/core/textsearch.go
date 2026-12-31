// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Finding words in texts. Accents, upper case, and line breaks don't matter.

const (
	minContentQuery = 2
	maxTextMatches  = 2000

	snippetBefore = 50
	snippetAfter  = 110
)

// Call add with what is left of every character and where it was.
func foldEach(text string, add func(part string, at int)) {
	space := true
	for i := 0; i < len(text); {
		c := text[i]
		if c < utf8.RuneSelf {
			switch {
			case c == '-' && i+1 < len(text) && text[i+1] == '\n' && !space:
				// The word continues in the next line.
				i += 2
				continue
			case c <= ' ':
				if !space {
					add(" ", i)
				}
				space = true
			case c >= 'A' && c <= 'Z':
				add(string(rune(c+'a'-'A')), i)
				space = false
			default:
				add(text[i:i+1], i)
				space = false
			}
			i++
			continue
		}

		r, size := utf8.DecodeRuneInString(text[i:])
		switch r {
		case '\u00ad', '\u200b', '\ufeff':
			// Invisible.
		case '’', '‘', 'ʼ':
			add("'", i)
			space = false
		case '‐', '‑':
			add("-", i)
			space = false
		case 'œ', 'Œ':
			add("oe", i)
			space = false
		case 'æ', 'Æ':
			add("ae", i)
			space = false
		default:
			if unicode.IsSpace(r) {
				if !space {
					add(" ", i)
				}
				space = true
				break
			}
			for _, part := range norm.NFKD.String(text[i : i+size]) {
				if !unicode.Is(unicode.Mn, part) {
					add(string(unicode.ToLower(part)), i)
					space = false
				}
			}
		}
		i += size
	}
}

func foldText(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	foldEach(text, func(part string, _ int) { out.WriteString(part) })
	return out.String()
}

// A text and where every byte of it came from.
type foldedText struct {
	text   string
	places []int
	length int
}

func foldWithPlaces(text string) foldedText {
	var out strings.Builder
	places := make([]int, 0, len(text)+1)
	foldEach(text, func(part string, at int) {
		out.WriteString(part)
		for range len(part) {
			places = append(places, at)
		}
	})
	return foldedText{out.String(), places, len(text)}
}

// Get a range of the original text.
func (f *foldedText) original(start int, end int) (int, int) {
	from := f.places[start]
	to := f.length
	// Several bytes can belong to the same character.
	for i := end; i < len(f.places); i++ {
		if f.places[i] > f.places[end-1] {
			to = f.places[i]
			break
		}
	}
	return from, to
}

type textQuery struct {
	phrase string
	words  []string
}

func newTextQuery(query string) textQuery {
	phrase := strings.TrimSpace(foldText(query))
	words := strings.Fields(phrase)
	slices.Sort(words)
	return textQuery{phrase, slices.Compact(words)}
}

func isWordPart(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// Find the next place where a word starts with the given text. Names of files
// are short, but a document contains almost every combination of letters.
func indexOfWord(text string, word string, from int) int {
	first, _ := utf8.DecodeRuneInString(word)
	for from <= len(text)-len(word) {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return -1
		}
		i += from
		if before, size := utf8.DecodeLastRuneInString(text[:i]); size == 0 || !isWordPart(first) || !isWordPart(before) {
			return i
		}
		from = i + len(word)
	}
	return -1
}

func (q textQuery) isValid() bool { return utf8.RuneCountInString(q.phrase) >= minContentQuery }

// Whether a text contains all words.
func (q textQuery) matches(folded string) bool {
	for _, word := range q.words {
		if indexOfWord(folded, word, 0) < 0 {
			return false
		}
	}
	return len(q.words) > 0
}

type snippet struct {
	Before string `json:"before"`
	Match  string `json:"match"`
	After  string `json:"after"`
	// Starts at 1. This is 0 if the document has no pages.
	Page int `json:"page,omitempty"`
}

// The part of a text that shows best why it was found.
func (q textQuery) snippet(text string) snippet {
	folded := foldWithPlaces(text)
	start, length := indexOfWord(folded.text, q.phrase, 0), len(q.phrase)
	if start < 0 {
		// The longest word is usually the most interesting one.
		for _, word := range slices.SortedStableFunc(slices.Values(q.words), func(a, b string) int { return len(b) - len(a) }) {
			if start = indexOfWord(folded.text, word, 0); start >= 0 {
				length = len(word)
				break
			}
		}
	}
	if start < 0 || length == 0 {
		return snippet{}
	}
	from, to := folded.original(start, start+length)

	before := text[max(0, from-4*snippetBefore):from]
	if i := strings.LastIndexByte(before, '\f'); i >= 0 {
		before = before[i:]
	}
	after, _, _ := strings.Cut(text[to:min(len(text), to+4*snippetAfter)], "\f")
	before, after = strings.ToValidUTF8(before, ""), strings.ToValidUTF8(after, "")
	s := snippet{
		Before: strings.TrimLeft(oneLine(before), " "),
		Match:  oneLine(text[from:to]),
		After:  strings.TrimRight(oneLine(after), " "),
	}

	if runes := []rune(s.Before); len(runes) > snippetBefore {
		s.Before = string(runes[len(runes)-snippetBefore:])
		if _, rest, ok := strings.Cut(s.Before, " "); ok && rest != "" {
			s.Before = rest
		}
		s.Before = "…" + s.Before
	}
	if runes := []rune(s.After); len(runes) > snippetAfter {
		s.After = string(runes[:snippetAfter])
		if i := strings.LastIndexByte(s.After, ' '); i > 0 {
			s.After = s.After[:i]
		}
		s.After += "…"
	}
	if strings.ContainsRune(text, '\f') {
		s.Page = 1 + strings.Count(text[:from], "\f")
	}
	return s
}

// Spaces at the start and the end are kept because the parts are shown next to
// each other.
func oneLine(text string) string {
	var out strings.Builder
	space := false
	for _, r := range text {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space {
			out.WriteByte(' ')
		}
		space = false
		out.WriteRune(r)
	}
	if space {
		out.WriteByte(' ')
	}
	return out.String()
}

type pdfMatch struct {
	File int `json:"file"`
	Page int `json:"page"`
	// One for every line, see pdfTextBox.
	Boxes [][4]float64 `json:"boxes"`
}

// Find a text like the search of a browser does. If it doesn't exist, look for
// the single words.
func searchPages(pages []pdfPageText, query string) []pdfMatch {
	matches := []pdfMatch{}
	q := newTextQuery(query)
	if q.phrase == "" {
		return matches
	}
	folded := make([]foldedText, len(pages))
	for i := range pages {
		folded[i] = foldWithPlaces(pages[i].text)
	}
	find := func(texts []string) {
		for number := range pages {
			type span struct{ start, end int }
			var spans []span
			for _, text := range texts {
				for from := 0; len(matches)+len(spans) < maxTextMatches; {
					i := strings.Index(folded[number].text[from:], text)
					if i < 0 {
						break
					}
					start, end := folded[number].original(from+i, from+i+len(text))
					spans = append(spans, span{start, end})
					from += i + len(text)
				}
			}
			slices.SortStableFunc(spans, func(a, b span) int { return a.start - b.start })
			for _, s := range spans {
				if boxes := pages[number].area(s.start, s.end); len(boxes) > 0 {
					matches = append(matches, pdfMatch{Page: number, Boxes: boxes})
				}
			}
		}
	}
	if find([]string{q.phrase}); len(matches) == 0 && len(q.words) > 1 {
		find(q.words)
	}
	return matches
}

// Where a part of the text is.
func (p *pdfPageText) area(start int, end int) [][4]float64 {
	var boxes [][4]float64
	last := 0
	first, _ := slices.BinarySearchFunc(p.boxes, start, func(b pdfTextBox, start int) int { return b.start - start })
	if first > 0 && (first == len(p.boxes) || p.boxes[first].start > start) {
		// A single box can have several characters, like "fi".
		if !strings.ContainsAny(p.text[p.boxes[first-1].start:start], " \n") {
			first--
		}
	}
	for _, b := range p.boxes[first:] {
		if b.start >= end {
			break
		}
		if len(boxes) == 0 || strings.Contains(p.text[last:b.start], "\n") {
			boxes = append(boxes, b.box)
		} else {
			box := &boxes[len(boxes)-1]
			*box = [4]float64{min(box[0], b.box[0]), min(box[1], b.box[1]), max(box[2], b.box[2]), max(box[3], b.box[3])}
		}
		last = b.start
	}
	return boxes
}
