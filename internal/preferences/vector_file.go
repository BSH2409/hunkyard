package preferences

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

// vectorEntry is one stored vector: a key (a rule or prompt id), a tag (the
// rule text's digest, or the prompt's request type) and the vector.
type vectorEntry struct {
	key, tag string
	vector   []float32
}

var vectorFileMagic = []byte("HYVF1\x00\x00\x00")

// encodeVectorFile lays entries out as: magic, u32 count, u32 dimensions,
// then per entry u16 key length, key, u16 tag length, tag, and the vector.
func encodeVectorFile(entries []vectorEntry, dim int) []byte {
	var b bytes.Buffer
	b.Write(vectorFileMagic)
	_ = binary.Write(&b, binary.LittleEndian, [2]uint32{uint32(len(entries)), uint32(dim)})
	for _, e := range entries {
		for _, text := range []string{e.key, e.tag} {
			_ = binary.Write(&b, binary.LittleEndian, uint16(len(text)))
			b.WriteString(text)
		}
		for _, x := range e.vector {
			_ = binary.Write(&b, binary.LittleEndian, math.Float32bits(x))
		}
	}
	return b.Bytes()
}

var errVectorFile = errors.New("malformed vector file")

func decodeVectorFile(data []byte) ([]vectorEntry, error) {
	if len(data) < 16 || !bytes.Equal(data[:8], vectorFileMagic) {
		return nil, errVectorFile
	}
	count := int(binary.LittleEndian.Uint32(data[8:]))
	dim := int(binary.LittleEndian.Uint32(data[12:]))
	at := 16
	text := func() (string, bool) {
		if at+2 > len(data) {
			return "", false
		}
		n := int(binary.LittleEndian.Uint16(data[at:]))
		at += 2
		if at+n > len(data) {
			return "", false
		}
		value := string(data[at : at+n])
		at += n
		return value, true
	}
	entries := make([]vectorEntry, 0, count)
	for range count {
		key, ok := text()
		if !ok {
			return nil, errVectorFile
		}
		tag, ok := text()
		if !ok || at+4*dim > len(data) {
			return nil, errVectorFile
		}
		vector := make([]float32, dim)
		for j := range vector {
			vector[j] = math.Float32frombits(binary.LittleEndian.Uint32(data[at+4*j:]))
		}
		at += 4 * dim
		entries = append(entries, vectorEntry{key: key, tag: tag, vector: vector})
	}
	return entries, nil
}
