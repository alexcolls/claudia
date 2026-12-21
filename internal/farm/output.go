package farm

import (
	"bufio"
	"errors"
	"io"
	"strings"
)

// maxLine is the longest line of CLI output that's kept.
const maxLine = 64 << 20

// lineReader reads lines of any size up to maxLine. bufio.Scanner would stop at its buffer
// limit, which then blocks the CLI on a full pipe. An oversized line is dropped, never
// truncated, so it can't parse as something else.
type lineReader struct{ br *bufio.Reader }

func newLineReader(r io.Reader) lineReader { return lineReader{bufio.NewReaderSize(r, 1<<20)} }

// next returns a line with its newline. The last one can come with io.EOF.
func (r lineReader) next() ([]byte, error) {
	var line []byte
	over := false
	for {
		frag, err := r.br.ReadSlice('\n')
		if !over {
			line = append(line, frag...)
			if len(line) > maxLine {
				over, line = true, nil
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
