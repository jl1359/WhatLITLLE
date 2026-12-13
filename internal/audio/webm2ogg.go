// El paquete audio convierte grabaciones WebM/Opus del navegador a formato Ogg/Opus
// compatible con las notas de voz nativas de WhatsApp, sin depender de ffmpeg.
package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/rand"
)

// Result holds Ogg/Opus bytes plus metadata useful for WhatsApp PTT voice messages.
type Result struct {
	OggBytes []byte
	Seconds  uint32
	Waveform []byte // 64 samples, 0..100
}

var oggCRCTable [256]uint32

func init() {
	for i := 0; i < 256; i++ {
		r := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if r&0x80000000 != 0 {
				r = (r << 1) ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		oggCRCTable[i] = r
	}
}

func oggCRC(data []byte) uint32 {
	var crc uint32
	for _, b := range data {
		crc = (crc << 8) ^ oggCRCTable[byte(crc>>24)^b]
	}
	return crc
}

// ConvertToOggOpus accepts either an existing Ogg/Opus byte stream or a WebM/Opus stream
// (as produced by Chromium/Edge MediaRecorder) and returns a valid Ogg/Opus stream.
func ConvertToOggOpus(input []byte) (*Result, error) {
	if len(input) < 16 {
		return nil, errors.New("audio input too short")
	}

	// Already OggS container
	if bytes.HasPrefix(input, []byte("OggS")) {
		secs := estimateOggDuration(input)
		return &Result{
			OggBytes: input,
			Seconds:  secs,
			Waveform: generateSyntheticWaveform(input, 64),
		}, nil
	}

	// WebM/EBML container (magic 0x1A 0x45 0xDF 0xA3)
	if len(input) >= 4 && input[0] == 0x1A && input[1] == 0x45 && input[2] == 0xDF && input[3] == 0xA3 {
		return remuxWebMToOgg(input)
	}

	return nil, errors.New("unsupported audio container (expected Ogg or WebM Opus)")
}

func remuxWebMToOgg(data []byte) (*Result, error) {
	var packets [][]byte
	var codecPrivate []byte
	channels := byte(1)

	var parse func(buf []byte)
	parse = func(buf []byte) {
		pos := 0
		for pos < len(buf) {
			id, idLen, ok := readEBMLID(buf[pos:])
			if !ok {
				return
			}
			pos += idLen
			if pos >= len(buf) {
				return
			}
			size, sizeLen, unknownSize, ok := readEBMLSize(buf[pos:])
			if !ok {
				return
			}
			pos += sizeLen

			var payload []byte
			if unknownSize || pos+int(size) > len(buf) {
				payload = buf[pos:]
				pos = len(buf)
			} else {
				payload = buf[pos : pos+int(size)]
				pos += int(size)
			}

			switch id {
			case 0x18538067, // Segment
				0x1654AE6B, // Tracks
				0xAE,       // TrackEntry
				0xE1,       // Audio
				0x1F43B675, // Cluster
				0xA0:       // BlockGroup
				parse(payload)
			case 0x63A2: // CodecPrivate
				if bytes.HasPrefix(payload, []byte("OpusHead")) && len(payload) >= 19 {
					codecPrivate = append([]byte(nil), payload...)
					channels = payload[9]
				}
			case 0x9F: // Channels
				if len(payload) > 0 && payload[len(payload)-1] > 0 {
					channels = payload[len(payload)-1]
				}
			case 0xA3, 0xA1: // SimpleBlock, Block
				extracted := extractOpusPacketsFromBlock(payload)
				packets = append(packets, extracted...)
			}
		}
	}

	parse(data)

	if len(packets) == 0 {
		return nil, errors.New("no Opus packets found in WebM stream")
	}

	var opusHead []byte
	if len(codecPrivate) >= 19 {
		opusHead = codecPrivate
	} else {
		opusHead = make([]byte, 19)
		copy(opusHead[0:8], "OpusHead")
		opusHead[8] = 1                                         // version
		opusHead[9] = channels                                  // channel count
		binary.LittleEndian.PutUint16(opusHead[10:12], 312)     // pre-skip (typical 48kHz)
		binary.LittleEndian.PutUint32(opusHead[12:16], 48000)   // input sample rate
		binary.LittleEndian.PutUint16(opusHead[16:18], 0)       // output gain
		opusHead[18] = 0                                        // channel mapping family
	}

	vendor := "WhatLITLLE"
	opusTags := make([]byte, 8+4+len(vendor)+4)
	copy(opusTags[0:8], "OpusTags")
	binary.LittleEndian.PutUint32(opusTags[8:12], uint32(len(vendor)))
	copy(opusTags[12:12+len(vendor)], vendor)
	binary.LittleEndian.PutUint32(opusTags[12+len(vendor):], 0)

	serial := rand.Uint32()
	if serial == 0 {
		serial = 0x574C4954
	}

	var out bytes.Buffer
	var seq uint32

	// Page 0: BOS + OpusHead
	writeOggPage(&out, 0x02, 0, serial, seq, [][]byte{opusHead})
	seq++

	// Page 1: OpusTags
	writeOggPage(&out, 0x00, 0, serial, seq, [][]byte{opusTags})
	seq++

	// Audio pages: batch up to 20 packets per page (~400ms each)
	const maxPacketsPerPage = 20
	var granule uint64
	var pagePackets [][]byte
	var packetSizes []int

	for i, pkt := range packets {
		granule += uint64(opusPacketSamples(pkt))
		pagePackets = append(pagePackets, pkt)
		packetSizes = append(packetSizes, len(pkt))

		isLast := i == len(packets)-1
		if len(pagePackets) >= maxPacketsPerPage || isLast {
			var headerType byte
			if isLast {
				headerType = 0x04 // EOS
			}
			writeOggPage(&out, headerType, granule, serial, seq, pagePackets)
			seq++
			pagePackets = pagePackets[:0]
		}
	}

	secs := uint32(math.Round(float64(granule) / 48000.0))
	if secs == 0 {
		secs = 1
	}

	return &Result{
		OggBytes: out.Bytes(),
		Seconds:  secs,
		Waveform: waveformFromPacketSizes(packetSizes, 64),
	}, nil
}

func readEBMLID(b []byte) (uint32, int, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	first := b[0]
	length := 1
	mask := byte(0x80)
	for length <= 4 && (first&mask) == 0 {
		mask >>= 1
		length++
	}
	if length > 4 || length > len(b) {
		return 0, 0, false
	}
	var id uint32
	for i := 0; i < length; i++ {
		id = (id << 8) | uint32(b[i])
	}
	return id, length, true
}

func readEBMLSize(b []byte) (uint64, int, bool, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false, false
	}
	first := b[0]
	length := 1
	mask := byte(0x80)
	for length <= 8 && (first&mask) == 0 {
		mask >>= 1
		length++
	}
	if length > 8 || length > len(b) {
		return 0, 0, false, false
	}
	val := uint64(first & (mask - 1))
	allOnes := uint64(mask - 1)
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(b[i])
		allOnes = (allOnes << 8) | 0xFF
	}
	unknown := val == allOnes
	return val, length, unknown, true
}

func extractOpusPacketsFromBlock(block []byte) [][]byte {
	// Skip TrackNumber VINT
	_, trackLen, _, ok := readEBMLSize(block)
	if !ok || trackLen+3 >= len(block) {
		return nil
	}
	pos := trackLen
	// Skip 2 bytes timecode
	pos += 2
	flags := block[pos]
	pos++

	lacing := (flags >> 1) & 0x03
	if lacing == 0 {
		pkt := block[pos:]
		if len(pkt) == 0 {
			return nil
		}
		cp := make([]byte, len(pkt))
		copy(cp, pkt)
		return [][]byte{cp}
	}

	if pos >= len(block) {
		return nil
	}
	numFrames := int(block[pos]) + 1
	pos++

	switch lacing {
	case 2: // Fixed-size lacing
		rem := len(block) - pos
		if numFrames <= 0 || rem%numFrames != 0 {
			return nil
		}
		frameSize := rem / numFrames
		out := make([][]byte, 0, numFrames)
		for i := 0; i < numFrames; i++ {
			pkt := make([]byte, frameSize)
			copy(pkt, block[pos:pos+frameSize])
			out = append(out, pkt)
			pos += frameSize
		}
		return out
	case 1: // Xiph lacing
		sizes := make([]int, numFrames)
		sum := 0
		for i := 0; i < numFrames-1; i++ {
			sz := 0
			for pos < len(block) {
				v := int(block[pos])
				pos++
				sz += v
				if v < 255 {
					break
				}
			}
			sizes[i] = sz
			sum += sz
		}
		if pos+sum > len(block) {
			return nil
		}
		sizes[numFrames-1] = len(block) - pos - sum
		out := make([][]byte, 0, numFrames)
		for _, sz := range sizes {
			if sz <= 0 || pos+sz > len(block) {
				return nil
			}
			pkt := make([]byte, sz)
			copy(pkt, block[pos:pos+sz])
			out = append(out, pkt)
			pos += sz
		}
		return out
	default:
		// Fallback for EBML lacing: treat remainder as single packet
		if pos < len(block) {
			cp := make([]byte, len(block)-pos)
			copy(cp, block[pos:])
			return [][]byte{cp}
		}
		return nil
	}
}

// opusPacketSamples returns the number of 48kHz samples in an Opus packet per RFC 6716.
func opusPacketSamples(pkt []byte) int {
	if len(pkt) == 0 {
		return 960
	}
	toc := pkt[0]
	cfg := toc >> 3
	code := toc & 0x03

	var frameSamples int
	switch {
	case cfg < 12: // SILK-only
		switch cfg % 4 {
		case 0:
			frameSamples = 480
		case 1:
			frameSamples = 960
		case 2:
			frameSamples = 1920
		default:
			frameSamples = 2880
		}
	case cfg < 16: // Hybrid
		if cfg%2 == 0 {
			frameSamples = 480
		} else {
			frameSamples = 960
		}
	default: // CELT-only
		switch cfg % 4 {
		case 0:
			frameSamples = 120
		case 1:
			frameSamples = 240
		case 2:
			frameSamples = 480
		default:
			frameSamples = 960
		}
	}

	var frameCount int
	switch code {
	case 0:
		frameCount = 1
	case 1, 2:
		frameCount = 2
	case 3:
		if len(pkt) >= 2 {
			frameCount = int(pkt[1] & 0x3F)
		}
		if frameCount == 0 {
			frameCount = 1
		}
	}
	return frameSamples * frameCount
}

func writeOggPage(dst *bytes.Buffer, headerType byte, granule uint64, serial, seq uint32, packets [][]byte) {
	var segTable []byte
	var bodyLen int
	for _, p := range packets {
		n := len(p)
		bodyLen += n
		for n >= 255 {
			segTable = append(segTable, 255)
			n -= 255
		}
		segTable = append(segTable, byte(n))
	}

	page := make([]byte, 27+len(segTable)+bodyLen)
	copy(page[0:4], "OggS")
	page[4] = 0 // stream structure version
	page[5] = headerType
	binary.LittleEndian.PutUint64(page[6:14], granule)
	binary.LittleEndian.PutUint32(page[14:18], serial)
	binary.LittleEndian.PutUint32(page[18:22], seq)
	// CRC at [22:26] left 0 during calculation
	page[26] = byte(len(segTable))
	copy(page[27:27+len(segTable)], segTable)

	offset := 27 + len(segTable)
	for _, p := range packets {
		copy(page[offset:offset+len(p)], p)
		offset += len(p)
	}

	crc := oggCRC(page)
	binary.LittleEndian.PutUint32(page[22:26], crc)
	dst.Write(page)
}

func estimateOggDuration(ogg []byte) uint32 {
	// Find last OggS header and read its granule position (48kHz for Opus)
	idx := bytes.LastIndex(ogg, []byte("OggS"))
	if idx >= 0 && idx+14 <= len(ogg) {
		granule := binary.LittleEndian.Uint64(ogg[idx+6 : idx+14])
		if granule > 0 && granule != math.MaxUint64 {
			secs := uint32(math.Round(float64(granule) / 48000.0))
			if secs > 0 {
				return secs
			}
		}
	}
	return 1
}

func waveformFromPacketSizes(sizes []int, bars int) []byte {
	wf := make([]byte, bars)
	if len(sizes) == 0 {
		return wf
	}
	maxSz := 1
	for _, s := range sizes {
		if s > maxSz {
			maxSz = s
		}
	}
	for i := 0; i < bars; i++ {
		start := i * len(sizes) / bars
		end := (i + 1) * len(sizes) / bars
		if end <= start {
			end = start + 1
		}
		if end > len(sizes) {
			end = len(sizes)
		}
		sum := 0
		for j := start; j < end; j++ {
			sum += sizes[j]
		}
		avg := float64(sum) / float64(end-start)
		val := int(math.Round((avg / float64(maxSz)) * 90.0)) + 8
		if val > 100 {
			val = 100
		}
		wf[i] = byte(val)
	}
	return wf
}

func generateSyntheticWaveform(data []byte, bars int) []byte {
	wf := make([]byte, bars)
	if len(data) == 0 {
		return wf
	}
	step := len(data) / bars
	if step < 1 {
		step = 1
	}
	for i := 0; i < bars; i++ {
		idx := (i * step) % len(data)
		wf[i] = byte(15 + (int(data[idx]) % 70))
	}
	return wf
}
