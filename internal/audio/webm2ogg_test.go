package audio

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestConvertWebMToOggOpus(t *testing.T) {
	// Build a minimal valid EBML/WebM stream with 3 Opus SimpleBlocks
	// Opus packet TOC = 0x78 (config 15 -> hybrid 20ms = 960 samples, 1 frame)
	opusPkt := []byte{0x78, 0x01, 0x02, 0x03, 0x04, 0x05}
	makeSimpleBlock := func(tc int16, pkt []byte) []byte {
		var b bytes.Buffer
		b.WriteByte(0x81) // Track 1
		var tcBytes [2]byte
		binary.BigEndian.PutUint16(tcBytes[:], uint16(tc))
		b.Write(tcBytes[:])
		b.WriteByte(0x80) // Flags: keyframe, no lacing
		b.Write(pkt)
		return wrapEBML(0xA3, b.Bytes())
	}

	var cluster bytes.Buffer
	cluster.Write(makeSimpleBlock(0, opusPkt))
	cluster.Write(makeSimpleBlock(20, opusPkt))
	cluster.Write(makeSimpleBlock(40, opusPkt))

	var webm bytes.Buffer
	// EBML Header
	webm.Write(wrapEBML(0x1A45DFA3, []byte{0x42, 0x86, 0x81, 0x01}))
	// Segment with Cluster
	webm.Write(wrapEBML(0x18538067, wrapEBML(0x1F43B675, cluster.Bytes())))

	res, err := ConvertToOggOpus(webm.Bytes())
	if err != nil {
		t.Fatalf("ConvertToOggOpus failed: %v", err)
	}
	if !bytes.HasPrefix(res.OggBytes, []byte("OggS")) {
		t.Fatalf("expected OggS prefix")
	}
	if !bytes.Contains(res.OggBytes, []byte("OpusHead")) {
		t.Fatalf("expected OpusHead")
	}
	if !bytes.Contains(res.OggBytes, []byte("OpusTags")) {
		t.Fatalf("expected OpusTags")
	}
	if len(res.Waveform) != 64 {
		t.Fatalf("expected 64 waveform bytes, got %d", len(res.Waveform))
	}
	if res.Seconds < 1 {
		t.Fatalf("expected >= 1 second, got %d", res.Seconds)
	}

	// Verify CRC of every OggS page
	ogg := res.OggBytes
	pos := 0
	pages := 0
	for pos < len(ogg) {
		if !bytes.Equal(ogg[pos:pos+4], []byte("OggS")) {
			t.Fatalf("invalid OggS header at offset %d", pos)
		}
		segCount := int(ogg[pos+26])
		bodyLen := 0
		for i := 0; i < segCount; i++ {
			bodyLen += int(ogg[pos+27+i])
		}
		pageLen := 27 + segCount + bodyLen
		pageCopy := append([]byte(nil), ogg[pos:pos+pageLen]...)
		expectedCRC := binary.LittleEndian.Uint32(pageCopy[22:26])
		pageCopy[22], pageCopy[23], pageCopy[24], pageCopy[25] = 0, 0, 0, 0
		actualCRC := oggCRC(pageCopy)
		if expectedCRC != actualCRC {
			t.Fatalf("page %d CRC mismatch: got %08x want %08x", pages, actualCRC, expectedCRC)
		}
		pos += pageLen
		pages++
	}
	if pages != 3 {
		t.Fatalf("expected 3 Ogg pages (OpusHead, OpusTags, Audio), got %d", pages)
	}
}

func wrapEBML(id uint32, payload []byte) []byte {
	var out bytes.Buffer
	switch {
	case id > 0xFFFFFF:
		out.Write([]byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)})
	case id > 0xFFFF:
		out.Write([]byte{byte(id >> 16), byte(id >> 8), byte(id)})
	case id > 0xFF:
		out.Write([]byte{byte(id >> 8), byte(id)})
	default:
		out.WriteByte(byte(id))
	}
	// 1-byte size VINT for payloads < 126 bytes
	out.WriteByte(byte(0x80 | len(payload)))
	out.Write(payload)
	return out.Bytes()
}
