package parser

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrBinaryContent: the file has no specific parser and is not text. No retry
// can fix it; callers report it as an unsupported type.
var ErrBinaryContent = errors.New("parser: binary content, not text")

// binarySniffLen is how far LooksBinary looks, the same length git uses.
const binarySniffLen = 8000

// LooksBinary reports whether data is binary: a NUL byte in the first
// binarySniffLen bytes. Invalid UTF-8 is no criterion: Latin-1 text is
// accepted. UTF-16 text is accepted when it starts with a byte order mark.
func LooksBinary(data []byte) bool {
	head := data[:min(len(data), binarySniffLen)]
	return bytes.IndexByte(head, 0) >= 0 && !isUTF16(head)
}

// isUTF16 reports whether data starts with a UTF-16 byte order mark and its
// first binarySniffLen bytes are UTF-16 text: no NUL character (which also
// rules out UTF-32) and no unpaired surrogate, so binary data that happens to
// start with the mark does not pass.
func isUTF16(data []byte) bool {
	units := utf16Units(data[:min(len(data), binarySniffLen)])
	if n := len(units); n > 0 && units[n-1] >= 0xD800 && units[n-1] < 0xDC00 {
		units = units[:n-1] // pair cut off by the limit
	}
	if len(units) == 0 {
		return false
	}
	for _, r := range utf16.Decode(units) {
		if r == 0 || r == utf8.RuneError {
			return false
		}
	}
	return true
}

// utf16Units returns the code units after the byte order mark, or nil without
// a mark. An odd last byte is dropped.
func utf16Units(data []byte) []uint16 {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		order = binary.BigEndian
	default:
		return nil
	}
	data = data[2:]
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[2*i:])
	}
	return units
}

// builtinFactory only answers which parser claims a file; it never parses.
var builtinFactory = DefaultFactory(nil)

// IsUnsupportedBinary reports whether a file from an external source is
// binary and nothing can read it: its extension is not supported and only the
// catch-all TextParser claims it. The MIME type counts too, because a title
// such as "Bericht 1.2" can be a PDF.
func IsUnsupportedBinary(mimeType, fileName string, data []byte) bool {
	return !IsKnownType(mimeType, fileName) && LooksBinary(data)
}

// IsKnownType reports whether the extension is supported or a specific parser
// claims the file, so IsUnsupportedBinary is false whatever it contains.
func IsKnownType(mimeType, fileName string) bool {
	if IsSupportedExtension(fileName) {
		return true
	}
	_, catchAll := builtinFactory.GetParser(mimeType, fileName).(*TextParser)
	return !catchAll
}

// IsStaleBinaryText reports whether res, a cached parse by p, may be a binary
// file read as text before TextParser rejected those. Callers treat it as a
// cache miss; a real text with a stray NUL is only read again.
func IsStaleBinaryText(p Parser, res *ParseResult) bool {
	_, catchAll := p.(*TextParser)
	return catchAll && res != nil && strings.IndexByte(res.Text, 0) >= 0
}
