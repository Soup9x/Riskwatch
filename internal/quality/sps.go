package quality

// picture is what a sequence header says about the video.
type picture struct {
	width, height int
	interlaced    bool
	// fps from the header (MPEG-2 only; H.264/HEVC rates come from PTS).
	fps float64
}

// h264SPS parses an H.264 sequence parameter set (NAL type 7, without
// its 1-byte header).
func h264SPS(rbsp []byte) (picture, bool) {
	r := &bitReader{b: rbsp}
	profile := r.u(8)
	r.skip(16) // constraint flags, level
	r.ue()     // seq_parameter_set_id
	chroma := uint64(1)
	switch profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		chroma = r.ue()
		if chroma == 3 && r.flag() { // separate_colour_plane
			chroma = 0
		}
		r.ue() // bit_depth_luma
		r.ue() // bit_depth_chroma
		r.skip(1)
		if r.flag() { // seq_scaling_matrix_present
			lists := 8
			if chroma == 3 {
				lists = 12
			}
			for i := range lists {
				if !r.flag() {
					continue
				}
				size := 16
				if i >= 6 {
					size = 64
				}
				last, next := int64(8), int64(8)
				for range size {
					if next != 0 {
						next = (last + r.se() + 256) % 256
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	}
	r.ue()          // log2_max_frame_num
	switch r.ue() { // pic_order_cnt_type
	case 0:
		r.ue()
	case 1:
		r.skip(1)
		r.se()
		r.se()
		n := r.ue()
		if n > 255 {
			return picture{}, false
		}
		for range n {
			r.se()
		}
	}
	r.ue()    // max_num_ref_frames
	r.skip(1) // gaps_in_frame_num_allowed
	wMbs := r.ue() + 1
	hMaps := r.ue() + 1
	frameMbsOnly := r.flag()
	if !frameMbsOnly {
		r.skip(1) // mb_adaptive_frame_field
	}
	r.skip(1) // direct_8x8_inference
	var cl, cr, ct, cb uint64
	if r.flag() {
		cl, cr, ct, cb = r.ue(), r.ue(), r.ue(), r.ue()
	}
	if r.err || wMbs > 1024 || hMaps > 1024 {
		return picture{}, false
	}
	fieldMul := uint64(2)
	if frameMbsOnly {
		fieldMul = 1
	}
	cropX, cropY := uint64(1), fieldMul
	switch chroma {
	case 1:
		cropX, cropY = 2, 2*fieldMul
	case 2:
		cropX = 2
	}
	w := int(wMbs*16) - int(cropX*(cl+cr))           //nolint:gosec // G115: bounded above
	h := int(fieldMul*hMaps*16) - int(cropY*(ct+cb)) //nolint:gosec // G115: bounded above
	if w <= 0 || h <= 0 {
		return picture{}, false
	}
	return picture{width: w, height: h, interlaced: !frameMbsOnly}, true
}

// hevcSPS parses an HEVC sequence parameter set (NAL type 33, without its
// 2-byte header).
func hevcSPS(rbsp []byte) (picture, bool) {
	r := &bitReader{b: rbsp}
	r.skip(4)                // sps_video_parameter_set_id
	subLayers := int(r.u(3)) //nolint:gosec // G115: 3 bits
	r.skip(1)
	// profile_tier_level: general profile (8 bits) and 32 compatibility
	// flags, then the source flags.
	r.skip(8 + 32)
	progressive := r.flag()
	interlaced := r.flag()
	r.skip(2 + 43 + 1 + 8) // non_packed, frame_only, reserved, inbld, level
	present := make([][2]bool, subLayers)
	for i := range subLayers {
		present[i] = [2]bool{r.flag(), r.flag()}
	}
	if subLayers > 0 {
		r.skip(2 * (8 - subLayers))
	}
	for _, p := range present {
		if p[0] {
			r.skip(88)
		}
		if p[1] {
			r.skip(8)
		}
	}
	r.ue() // sps_seq_parameter_set_id
	chroma := r.ue()
	if chroma == 3 && r.flag() {
		chroma = 0
	}
	w, h := r.ue(), r.ue()
	var cl, cr, ct, cb uint64
	if r.flag() {
		cl, cr, ct, cb = r.ue(), r.ue(), r.ue(), r.ue()
	}
	if r.err || w > 16384 || h > 16384 {
		return picture{}, false
	}
	sx, sy := uint64(1), uint64(1)
	switch chroma {
	case 1:
		sx, sy = 2, 2
	case 2:
		sx = 2
	}
	pw := int(w) - int(sx*(cl+cr)) //nolint:gosec // G115: bounded above
	ph := int(h) - int(sy*(ct+cb)) //nolint:gosec // G115: bounded above
	if pw <= 0 || ph <= 0 {
		return picture{}, false
	}
	return picture{width: pw, height: ph, interlaced: interlaced && !progressive}, true
}

// mpeg2Rates are frame_rate_code values.
var mpeg2Rates = [16]float64{0, 24000.0 / 1001, 24, 25, 30000.0 / 1001, 30, 50, 60000.0 / 1001, 60}

// mpeg2Seq parses an MPEG-2 sequence header (after 00 00 01 B3) and, when
// es holds it, the sequence extension that says whether it is progressive.
func mpeg2Seq(hdr []byte, es []byte) (picture, bool) {
	if len(hdr) < 4 {
		return picture{}, false
	}
	w := int(hdr[0])<<4 | int(hdr[1]>>4)
	h := int(hdr[1]&0x0f)<<8 | int(hdr[2])
	p := picture{width: w, height: h, fps: mpeg2Rates[hdr[3]&0x0f], interlaced: false}
	// Sequence extension: 00 00 01 B5, id 1.
	for i := 0; i+9 < len(es); i++ {
		if es[i] == 0 && es[i+1] == 0 && es[i+2] == 1 && es[i+3] == 0xb5 && es[i+4]>>4 == 1 {
			x := es[i+4:]
			p.interlaced = x[1]&0x08 == 0 // progressive_sequence
			p.width |= int(x[1]&0x01)<<13 | int(x[2]>>7)<<12
			p.height |= int(x[2]>>5&0x03) << 12
			break
		}
	}
	return p, w > 0 && h > 0
}
