package parser

import (
	"bytes"
	"errors"
	"strings"
)

// ErrBinaryContent: the file has no specific parser and is not text. No retry
// can fix it; callers report it as an unsupported type.
var ErrBinaryContent = errors.New("parser: binary content, not text")

// binarySniffLen is how far LooksBinary looks, the same length git uses.
const binarySniffLen = 8000

// LooksBinary reports whether data is binary: a NUL byte in the first
// binarySniffLen bytes. Invalid UTF-8 is no criterion: Latin-1 text is
// accepted. UTF-16 text counts as binary.
func LooksBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), binarySniffLen)], 0) >= 0
}

// builtinFactory only answers which parser claims a file; it never parses.
var builtinFactory = DefaultFactory(nil)

// IsUnsupportedBinary reports whether a file from an external source is
// binary and nothing can read it: its extension is not supported and only the
// catch-all TextParser claims it. The MIME type counts too, because a title
// such as "Bericht 1.2" can be a PDF.
func IsUnsupportedBinary(mimeType, fileName string, data []byte) bool {
	if IsSupportedExtension(fileName) || !LooksBinary(data) {
		return false
	}
	_, catchAll := builtinFactory.GetParser(mimeType, fileName).(*TextParser)
	return catchAll
}

// IsStaleBinaryText reports whether res, a cached parse by p, may be a binary
// file read as text before TextParser rejected those. Callers treat it as a
// cache miss; a real text with a stray NUL is only read again.
func IsStaleBinaryText(p Parser, res *ParseResult) bool {
	_, catchAll := p.(*TextParser)
	return catchAll && res != nil && strings.IndexByte(res.Text, 0) >= 0
}
