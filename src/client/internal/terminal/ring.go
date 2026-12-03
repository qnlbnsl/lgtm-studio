package terminal

// RingBytes is how much output of a terminal the machine keeps in memory: the last 64 KiB (part 9
// of stage 2, "Terminals": "No byte of a terminal is stored.").
const RingBytes = 64 << 10

// Ring keeps the last bytes of a terminal's output. It counts every byte of output from 0, so that
// a page that attaches with an offset gets the output from there, or the oldest kept output when
// that offset is gone. It is not safe for concurrent use.
type Ring struct {
	data []byte
	next uint64
}

// NewRing returns a ring that keeps the last size bytes.
func NewRing(size int) *Ring {
	if size < 1 {
		size = 1
	}
	return &Ring{data: make([]byte, size)}
}

// Write appends output.
func (r *Ring) Write(p []byte) {
	size := uint64(len(r.data))
	if uint64(len(p)) > size {
		r.next += uint64(len(p)) - size
		p = p[uint64(len(p))-size:]
	}
	for len(p) > 0 {
		at := r.next % size
		n := copy(r.data[at:], p)
		r.next += uint64(n)
		p = p[n:]
	}
}

// Next is the offset of the next byte of output.
func (r *Ring) Next() uint64 { return r.next }

// Oldest is the offset of the oldest byte that the ring still keeps.
func (r *Ring) Oldest() uint64 {
	size := uint64(len(r.data))
	if r.next < size {
		return 0
	}
	return r.next - size
}

// Since returns a copy of at most limit bytes of output from offset, with the offset of its first
// byte. An offset that the ring no longer keeps starts at the oldest kept byte, so that the start
// is larger than the offset asked for. An offset beyond the output starts at Next and is empty.
func (r *Ring) Since(offset uint64, limit int) (uint64, []byte) {
	start := min(max(offset, r.Oldest()), r.next)
	count := r.next - start
	if limit >= 0 && count > uint64(limit) {
		count = uint64(limit)
	}
	out := make([]byte, 0, count)
	size := uint64(len(r.data))
	for at := start; at < start+count; {
		from := at % size
		n := min(size-from, start+count-at)
		out = append(out, r.data[from:from+n]...)
		at += n
	}
	return start, out
}
