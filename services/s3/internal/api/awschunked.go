package api

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"strconv"
	"strings"

	"project/s3/internal/s3err"
)

const (
	// maxFramingLine bounds a chunk header line and a trailer line, CRLF included.
	maxFramingLine = 4096
	// maxTrailerLines bounds the number of trailer lines after the last chunk.
	maxTrailerLines = 16
)

var crlf = []byte("\r\n")

// chunkedReader decodes an aws-chunked body: chunks of
// "<hex size>[;chunk-signature=...]\r\n<data>\r\n", ended by a chunk of size 0
// that is followed by optional trailer lines and an empty line. Chunk
// signatures are not verified. Data is streamed; only a framing line is
// buffered, up to maxFramingLine bytes.
type chunkedReader struct {
	br *bufio.Reader
	// left is the number of data bytes still to read from the current chunk.
	left int64
	// afterData is set when the CRLF that ends a data chunk has not been read yet.
	afterData bool
	decoded   int64
	// want is the declared decoded size, -1 when it is not known.
	want    int64
	trailer map[string]string
	// err is sticky: the first failure, or io.EOF after a complete body.
	err error
}

// newChunkedReader decodes r. want is the declared decoded size or -1.
func newChunkedReader(r io.Reader, want int64) *chunkedReader {
	return &chunkedReader{br: bufio.NewReaderSize(r, maxFramingLine), want: want}
}

// Trailer returns the trailer lines of the body by lower-case name. It is
// complete once Read has returned io.EOF.
func (c *chunkedReader) Trailer() map[string]string { return c.trailer }

func (c *chunkedReader) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	for c.left == 0 {
		if err := c.nextChunk(); err != nil {
			c.err = err
			return 0, err
		}
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.br.Read(p)
	c.left -= int64(n)
	c.decoded += int64(n)
	if c.want >= 0 && c.decoded > c.want {
		c.err = s3err.Incomplete()
		return n, c.err
	}
	if err != nil {
		c.err = s3err.Incomplete()
		return n, c.err
	}
	return n, nil
}

// nextChunk reads the header of the next chunk. It returns io.EOF after the
// last chunk and its trailer.
func (c *chunkedReader) nextChunk() error {
	if c.afterData {
		var end [2]byte
		if _, err := io.ReadFull(c.br, end[:]); err != nil {
			return s3err.Incomplete()
		}
		if !bytes.Equal(end[:], crlf) {
			return malformedChunks()
		}
		c.afterData = false
	}
	line, err := c.readLine()
	if err != nil {
		return err
	}
	sizeText, _, _ := strings.Cut(line, ";")
	size, err := strconv.ParseUint(strings.TrimSpace(sizeText), 16, 63)
	if err != nil {
		return malformedChunks()
	}
	if size > 0 {
		c.left = int64(size)
		c.afterData = true
		return nil
	}
	if err := c.readTrailer(); err != nil {
		return err
	}
	if c.want >= 0 && c.decoded != c.want {
		return s3err.Incomplete()
	}
	return io.EOF
}

// readTrailer reads the lines after the last chunk up to the empty line.
func (c *chunkedReader) readTrailer() error {
	for n := 0; ; n++ {
		line, err := c.readLine()
		if err != nil {
			return err
		}
		if line == "" {
			return nil
		}
		if n >= maxTrailerLines {
			return malformedChunks()
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return malformedChunks()
		}
		if c.trailer == nil {
			c.trailer = map[string]string{}
		}
		c.trailer[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
}

// readLine reads one CRLF-terminated line of at most maxFramingLine bytes and returns it without the CRLF.
func (c *chunkedReader) readLine() (string, error) {
	// INV OBJ-5: a framing line never exceeds the bound of the reader buffer.
	line, err := c.br.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return "", malformedChunks()
	case err != nil:
		return "", s3err.Incomplete()
	}
	if !bytes.HasSuffix(line, crlf) {
		return "", malformedChunks()
	}
	return string(line[:len(line)-len(crlf)]), nil
}

func malformedChunks() *s3err.Error {
	return invalidArgument("The aws-chunked request body is malformed.")
}
