// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"bytes"
	"strconv"
)

// The parts of content streams and of character maps. Both use the same syntax.
// Values are float64, tokenName, tokenString, tokenList, tokenDict, and tokenOperator.
type (
	tokenName     string
	tokenString   string
	tokenList     []any
	tokenDict     map[string]any
	tokenOperator string
)

type pdfScanner struct {
	data []byte
	pos  int
}

const maxPDFNesting = 32

func isPDFSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isPDFDelimiter(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func (s *pdfScanner) skipSpace() {
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		if c == '%' {
			for s.pos < len(s.data) && s.data[s.pos] != '\n' && s.data[s.pos] != '\r' {
				s.pos++
			}
		} else if !isPDFSpace(c) {
			return
		} else {
			s.pos++
		}
	}
}

// The next value, or nil at the end. Whatever is wrong is skipped because
// other programs show such files too.
func (s *pdfScanner) next() any { return s.value(0) }

func (s *pdfScanner) value(depth int) any {
	for {
		s.skipSpace()
		if s.pos >= len(s.data) {
			return nil
		}
		c := s.data[s.pos]
		switch {
		case c == '/':
			s.pos++
			return tokenName(s.name())
		case c == '(':
			s.pos++
			return s.literal()
		case c == '<' && s.pos+1 < len(s.data) && s.data[s.pos+1] == '<':
			s.pos += 2
			list := s.list(depth, ">")
			if s.pos < len(s.data) && s.data[s.pos] == '>' {
				s.pos++
			}
			dict := tokenDict{}
			for i := 0; i+1 < len(list); i += 2 {
				if name, ok := list[i].(tokenName); ok {
					dict[string(name)] = list[i+1]
				}
			}
			return dict
		case c == '<':
			s.pos++
			return s.hex()
		case c == '[':
			s.pos++
			return s.list(depth, "]")
		case isPDFDelimiter(c):
			s.pos++
			return tokenOperator(c)
		}

		start := s.pos
		for s.pos < len(s.data) && !isPDFSpace(s.data[s.pos]) && !isPDFDelimiter(s.data[s.pos]) {
			s.pos++
		}
		word := string(s.data[start:s.pos])
		if c == '+' || c == '-' || c == '.' || c >= '0' && c <= '9' {
			if number, err := strconv.ParseFloat(word, 64); err == nil {
				return number
			}
			// Some programs write things like "--1" or "0.0.1".
			return 0.0
		}
		return tokenOperator(word)
	}
}

func (s *pdfScanner) list(depth int, end tokenOperator) tokenList {
	list := tokenList{}
	for depth < maxPDFNesting {
		value := s.value(depth + 1)
		if value == nil || value == end {
			return list
		}
		list = append(list, value)
	}
	return list
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (s *pdfScanner) name() string {
	var name []byte
	for s.pos < len(s.data) && !isPDFSpace(s.data[s.pos]) && !isPDFDelimiter(s.data[s.pos]) {
		c := s.data[s.pos]
		if c == '#' && s.pos+2 < len(s.data) {
			if a, b := unhex(s.data[s.pos+1]), unhex(s.data[s.pos+2]); a >= 0 && b >= 0 {
				c = byte(a<<4 | b)
				s.pos += 2
			}
		}
		name = append(name, c)
		s.pos++
	}
	return string(name)
}

func (s *pdfScanner) hex() tokenString {
	var text []byte
	high := -1
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		s.pos++
		if c == '>' {
			break
		}
		digit := unhex(c)
		if digit < 0 {
			continue
		} else if high < 0 {
			high = digit
		} else {
			text = append(text, byte(high<<4|digit))
			high = -1
		}
	}
	if high >= 0 {
		text = append(text, byte(high<<4))
	}
	return tokenString(text)
}

func (s *pdfScanner) literal() tokenString {
	var text []byte
	for depth := 1; s.pos < len(s.data); {
		c := s.data[s.pos]
		s.pos++
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return tokenString(text)
			}
		case '\\':
			if s.pos >= len(s.data) {
				return tokenString(text)
			}
			c = s.data[s.pos]
			s.pos++
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r', '\n':
				// The string continues in the next line.
				if c == '\r' && s.pos < len(s.data) && s.data[s.pos] == '\n' {
					s.pos++
				}
				continue
			default:
				if c >= '0' && c <= '7' {
					code := int(c - '0')
					for i := 0; i < 2 && s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '7'; i++ {
						code = code<<3 | int(s.data[s.pos]-'0')
						s.pos++
					}
					c = byte(code)
				}
			}
		}
		text = append(text, c)
	}
	return tokenString(text)
}

// Skip an image that is part of a content stream. It can contain anything.
func (s *pdfScanner) skipImage() {
	for s.pos < len(s.data) {
		i := bytes.Index(s.data[s.pos:], []byte("EI"))
		if i < 0 {
			s.pos = len(s.data)
			return
		}
		start, end := s.pos+i, s.pos+i+2
		s.pos = end
		if start == 0 || !isPDFSpace(s.data[start-1]) || end < len(s.data) && !isPDFSpace(s.data[end]) {
			continue
		}
		// Text has to follow, otherwise this was a part of the image.
		isText := true
		for _, c := range s.data[end:min(end+12, len(s.data))] {
			isText = isText && (c >= ' ' && c < 0x7f || isPDFSpace(c) && c != 0)
		}
		if isText {
			return
		}
	}
}
