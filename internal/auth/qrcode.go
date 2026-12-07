package auth

import (
	"errors"
	"fmt"
	"math/bits"
	"strings"
)

const qrQuietZone = 4

// QR Model 2, error correction level M. Each row is indexed by version.
var qrECCPerBlock = [...]int{
	0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
	26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
}
var qrBlockCount = [...]int{
	0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
	17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
}

func qrSVG(text string) (string, error) {
	for version := 1; version <= 40; version++ {
		countBits := 8
		if version >= 10 {
			countBits = 16
		}
		if len(text) >= 1<<countBits || 4+countBits+8*len(text) > 8*qrDataCodewords(version) {
			continue
		}
		var data qrBits
		data.add(4, 4) // Byte mode.
		data.add(len(text), countBits)
		for i := range len(text) {
			data.add(int(text[i]), 8)
		}
		qr := newQR(version, data)
		qr.chooseMask()
		return qr.svg(), nil
	}
	return "", errors.New("text exceeds QR level M capacity")
}

type qrBits struct {
	bytes []byte
	len   int
}

func (b *qrBits) add(value, width int) {
	for i := width - 1; i >= 0; i-- {
		if b.len%8 == 0 {
			b.bytes = append(b.bytes, 0)
		}
		b.bytes[b.len/8] |= byte((value>>i)&1) << (7 - b.len%8)
		b.len++
	}
}

func qrRawCodewords(version int) int {
	// All modules except the function patterns. Partial bytes are remainder bits.
	modules := (16*version+128)*version + 64
	if version >= 2 {
		align := version/7 + 2
		modules -= (25*align-10)*align - 55
		if version >= 7 {
			modules -= 36
		}
	}
	return modules / 8
}

func qrDataCodewords(version int) int {
	return qrRawCodewords(version) - qrBlockCount[version]*qrECCPerBlock[version]
}

func qrCodewords(version int, data qrBits) []byte {
	capacity := qrDataCodewords(version)
	data.add(0, min(4, capacity*8-data.len))
	data.add(0, (8-data.len%8)%8)
	for pad := byte(0xec); len(data.bytes) < capacity; pad ^= 0xec ^ 0x11 {
		data.bytes = append(data.bytes, pad)
	}

	blockCount, eccSize := qrBlockCount[version], qrECCPerBlock[version]
	shortSize, longCount := capacity/blockCount, capacity%blockCount
	divisor := qrRSDivisor(eccSize)
	blocks, ecc := make([][]byte, blockCount), make([][]byte, blockCount)
	for i := range blocks {
		size := shortSize
		if i >= blockCount-longCount {
			size++
		}
		blocks[i], data.bytes = data.bytes[:size], data.bytes[size:]
		ecc[i] = qrRSRemainder(blocks[i], divisor)
	}

	result := make([]byte, 0, qrRawCodewords(version))
	for column := 0; column <= shortSize; column++ {
		for _, block := range blocks {
			if column < len(block) {
				result = append(result, block[column])
			}
		}
	}
	for column := range eccSize {
		for _, block := range ecc {
			result = append(result, block[column])
		}
	}
	return result
}

func qrRSMultiply(x, y byte) byte {
	// GF(256) with primitive polynomial x^8 + x^4 + x^3 + x^2 + 1.
	var product byte
	for y != 0 {
		if y&1 != 0 {
			product ^= x
		}
		carry := x&0x80 != 0
		x <<= 1
		if carry {
			x ^= 0x1d
		}
		y >>= 1
	}
	return product
}

func qrRSDivisor(degree int) []byte {
	// Coefficients in descending order, with the leading 1 implicit.
	divisor := make([]byte, degree)
	divisor[degree-1] = 1
	root := byte(1)
	for range degree {
		for j := range divisor {
			divisor[j] = qrRSMultiply(divisor[j], root)
			if j+1 < degree {
				divisor[j] ^= divisor[j+1]
			}
		}
		root = qrRSMultiply(root, 2)
	}
	return divisor
}

func qrRSRemainder(data, divisor []byte) []byte {
	remainder := make([]byte, len(divisor))
	for _, value := range data {
		factor := value ^ remainder[0]
		copy(remainder, remainder[1:])
		remainder[len(remainder)-1] = 0
		for i, term := range divisor {
			remainder[i] ^= qrRSMultiply(term, factor)
		}
	}
	return remainder
}

const (
	qrDark = 1 << iota
	qrFunction
)

type qrMatrix struct {
	size    int
	modules []byte
}

func newQR(version int, data qrBits) *qrMatrix {
	size := 4*version + 17
	qr := &qrMatrix{size: size, modules: make([]byte, size*size)}
	qr.drawFunctions(version)
	qr.drawData(qrCodewords(version, data))
	return qr
}

func (qr *qrMatrix) dark(x, y int) bool {
	return qr.modules[y*qr.size+x]&qrDark != 0
}

func (qr *qrMatrix) setFunction(x, y int, dark bool) {
	value := byte(qrFunction)
	if dark {
		value |= qrDark
	}
	qr.modules[y*qr.size+x] = value
}

func (qr *qrMatrix) drawFunctions(version int) {
	for i := range qr.size {
		qr.setFunction(6, i, i%2 == 0)
		qr.setFunction(i, 6, i%2 == 0)
	}

	last := qr.size - 4
	qr.drawFinder(3, 3)
	qr.drawFinder(last, 3)
	qr.drawFinder(3, last)
	align := qrAlignment(version)
	for i, x := range align {
		for j, y := range align {
			if (i == 0 && (j == 0 || j == len(align)-1)) || (i == len(align)-1 && j == 0) {
				continue // The three finder patterns occupy those corners.
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					qr.setFunction(x+dx, y+dy, max(qrAbs(dx), qrAbs(dy)) != 1)
				}
			}
		}
	}
	qr.drawFormat(0) // Reserve both copies before placing any data.
	if version >= 7 {
		encoded := version<<12 | qrBCH(version<<12, 0x1f25)
		for i := range 18 {
			x, y := qr.size-11+i%3, i/3
			qr.setFunction(x, y, encoded>>i&1 != 0)
			qr.setFunction(y, x, encoded>>i&1 != 0)
		}
	}
}

func (qr *qrMatrix) drawFinder(x, y int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			col, row := x+dx, y+dy
			if col >= 0 && col < qr.size && row >= 0 && row < qr.size {
				ring := max(qrAbs(dx), qrAbs(dy))
				qr.setFunction(col, row, ring != 2 && ring != 4)
			}
		}
	}
}

func qrAlignment(version int) []int {
	if version == 1 {
		return nil
	}
	count := version/7 + 2
	step := (version*4 + count*2 + 1) / (count*2 - 2) * 2
	if version == 32 {
		step = 26
	}
	positions := make([]int, count)
	positions[0] = 6
	for i, pos := count-1, 4*version+10; i > 0; i, pos = i-1, pos-step {
		positions[i] = pos
	}
	return positions
}

func qrBCH(value, polynomial int) int {
	degree := bits.Len(uint(polynomial))
	for shift := bits.Len(uint(value)) - degree; shift >= 0; shift-- {
		if value>>(shift+degree-1)&1 != 0 {
			value ^= polynomial << shift
		}
	}
	return value
}

func (qr *qrMatrix) drawFormat(mask int) {
	// M's format bits are 00, so only the three mask bits contribute.
	format := (mask<<10 | qrBCH(mask<<10, 0x537)) ^ 0x5412
	bit := func(i int) bool { return format>>i&1 != 0 }
	for i := range 6 {
		qr.setFunction(8, i, bit(i))
	}
	qr.setFunction(8, 7, bit(6))
	qr.setFunction(8, 8, bit(7))
	qr.setFunction(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		qr.setFunction(14-i, 8, bit(i))
	}

	for i := range 8 {
		qr.setFunction(qr.size-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		qr.setFunction(8, qr.size-15+i, bit(i))
	}
	qr.setFunction(8, qr.size-8, true)
}

func (qr *qrMatrix) drawData(codewords []byte) {
	index := 0
	up := true
	for right := qr.size - 1; right > 0; right -= 2 {
		if right == 6 {
			right-- // Skip the timing column.
		}
		for row := range qr.size {
			y := row
			if up {
				y = qr.size - 1 - row
			}
			for x := right; x >= right-1; x-- {
				pos := y*qr.size + x
				if qr.modules[pos]&qrFunction == 0 && index < len(codewords)*8 {
					qr.modules[pos] = (codewords[index/8] >> (7 - index%8)) & qrDark
					index++
				}
			}
		}
		up = !up
	}
}

var qrMasks = [...]func(x, y int) bool{
	func(x, y int) bool { return (x+y)%2 == 0 },
	func(_, y int) bool { return y%2 == 0 },
	func(x, _ int) bool { return x%3 == 0 },
	func(x, y int) bool { return (x+y)%3 == 0 },
	func(x, y int) bool { return (y/2+x/3)%2 == 0 },
	func(x, y int) bool { return x*y%2+x*y%3 == 0 },
	func(x, y int) bool { return (x*y%2+x*y%3)%2 == 0 },
	func(x, y int) bool { return ((x+y)%2+x*y%3)%2 == 0 },
}

func (qr *qrMatrix) applyMask(mask int) {
	pattern := qrMasks[mask]
	for i := range qr.modules {
		if qr.modules[i]&qrFunction == 0 && pattern(i%qr.size, i/qr.size) {
			qr.modules[i] ^= qrDark
		}
	}
	qr.drawFormat(mask)
}

func (qr *qrMatrix) chooseMask() {
	bestMask, bestScore := 0, 1<<30
	for mask := range qrMasks {
		qr.applyMask(mask)
		if score := qr.penalty(); score < bestScore {
			bestMask, bestScore = mask, score
		}
		qr.applyMask(mask) // Restore the unmasked data before the next trial.
	}
	qr.applyMask(bestMask)
}

func (qr *qrMatrix) penalty() int {
	score, dark := 0, 0
	for y := range qr.size {
		for x := range qr.size {
			color := qr.dark(x, y)
			if color {
				dark++
			}
			if x > 0 && y > 0 && qr.dark(x-1, y) == color &&
				qr.dark(x, y-1) == color && qr.dark(x-1, y-1) == color {
				score += 3
			}
		}
		score += qr.linePenalty(y*qr.size, 1)
		score += qr.linePenalty(y, qr.size)
	}
	total := len(qr.modules)
	// Penalize each full 5 percentage points outside the centered range.
	score += 10 * ((qrAbs(dark*20-total*10)+total-1)/total - 1)
	return score
}

func (qr *qrMatrix) linePenalty(start, step int) int {
	score := 0
	// Include white padding at both ends for finder-like pattern detection.
	var runs [7]int
	addRun := func(length int, dark bool) {
		if runs[6] == 0 {
			length += qr.size
		}
		copy(runs[:6], runs[1:])
		runs[6] = length
		if dark {
			return
		}
		unit := runs[1]
		if unit > 0 && runs[2] == unit && runs[3] == 3*unit && runs[4] == unit && runs[5] == unit {
			if runs[0] >= 4*unit && runs[6] >= unit {
				score += 40
			}
			if runs[6] >= 4*unit && runs[0] >= unit {
				score += 40
			}
		}
	}
	color, length := false, 0
	for i := range qr.size {
		next := qr.modules[start+i*step]&qrDark != 0
		if next != color {
			addRun(length, color)
			color, length = next, 0
		}
		length++
		switch {
		case length == 5:
			score += 3
		case length > 5:
			score++
		}
	}
	if color {
		addRun(length, true)
		length = 0
	}
	addRun(length+qr.size, false)
	return score
}

func qrAbs(n int) int {
	return max(n, -n)
}

func (qr *qrMatrix) svg() string {
	size := qr.size + 2*qrQuietZone
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, size, size, size, size)
	for y := range qr.size {
		for x := 0; x < qr.size; {
			start := x
			for x < qr.size && qr.dark(x, y) {
				x++
			}
			if x == start {
				x++
				continue
			}
			fmt.Fprintf(&svg, "M%d %dh%dv1H%dz", start+qrQuietZone, y+qrQuietZone, x-start, start+qrQuietZone)
		}
	}
	svg.WriteString(`"/></svg>`)
	return svg.String()
}
