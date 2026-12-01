package deps

import "bytes"

// cappedBuffer keeps the first limit bytes written to it (all when limit is
// not positive) and reads every write as taken whole, so the child never
// blocks on a full pipe.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (buffer *cappedBuffer) Write(chunk []byte) (int, error) {
	if room := buffer.limit - buffer.Len(); buffer.limit > 0 && len(chunk) > room {
		buffer.Buffer.Write(chunk[:max(room, 0)])
		return len(chunk), nil
	}
	return buffer.Buffer.Write(chunk)
}
