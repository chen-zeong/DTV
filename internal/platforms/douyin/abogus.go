package douyin

import (
	"crypto/rand"
	"encoding/binary"
	"strings"
	"time"
	"unicode/utf16"
)

// 本文件是抖音 a_bogus 反爬签名的 Go 实现，算法与 web/enter、partition 等接口对齐：
//  1. SM3 哈希（GB/T 32905-2016）—— 将 query/body/UA 摘要写入主表
//  2. UA 按 UTF-16 码元做 RC4([0,1,14]) + s3 变体 base64 + 无盐 SM3
//  3. 44 项主表 + 浏览器指纹 + XOR 校验和，经 256 项 bigArray 置换表原地混淆
//  4. 12 字节随机前缀 + 混淆结果，经 s4 字母表 3→4 编码并按 4 的倍数补 '='
//
// 注意：每次调用都会复制局部 bigArray 副本，无共享可变状态，可并发安全调用。

/* ------------------------------------------------------------------ SM3 */

// sm3IV 是 SM3 的标准初始寄存器值（第 8 项为 0xB0FB0E4E）。
var sm3IV = [8]uint32{
	0x7380166F, 0x4914B2B9, 0x172442D7, 0xDA8A0600,
	0xA96F30BC, 0x163138AA, 0xE38DEE4D, 0xB0FB0E4E,
}

func rotl32(x uint32, n uint32) uint32 {
	n %= 32
	if n == 0 {
		return x
	}
	return (x << n) | (x >> (32 - n))
}

func sm3Tj(j int) uint32 {
	if j < 16 {
		return 0x79CC4519
	}
	return 0x7A879D8A
}

func sm3Ff(j int, x, y, z uint32) uint32 {
	if j < 16 {
		return x ^ y ^ z
	}
	return (x & y) | (x & z) | (y & z)
}

func sm3Gg(j int, x, y, z uint32) uint32 {
	if j < 16 {
		return x ^ y ^ z
	}
	return (x & y) | (^x & z)
}

// sm3Compress 压缩一个 64 字节块，就地更新寄存器。
func sm3Compress(reg *[8]uint32, block []byte) {
	var w [132]uint32
	for t := 0; t < 16; t++ {
		i := 4 * t
		w[t] = uint32(block[i])<<24 | uint32(block[i+1])<<16 | uint32(block[i+2])<<8 | uint32(block[i+3])
	}
	for j := 16; j < 68; j++ {
		a := w[j-16] ^ w[j-9] ^ rotl32(w[j-3], 15)
		a = a ^ rotl32(a, 15) ^ rotl32(a, 23)
		w[j] = a ^ rotl32(w[j-13], 7) ^ w[j-6]
	}
	for j := 0; j < 64; j++ {
		w[j+68] = w[j] ^ w[j+4]
	}

	a, b, c, d := reg[0], reg[1], reg[2], reg[3]
	e, f, g, h := reg[4], reg[5], reg[6], reg[7]

	for j := 0; j < 64; j++ {
		ss1 := rotl32(rotl32(a, 12)+e+rotl32(sm3Tj(j), uint32(j)), 7)
		ss2 := ss1 ^ rotl32(a, 12)
		tt1 := sm3Ff(j, a, b, c) + d + ss2 + w[j+68]
		tt2 := sm3Gg(j, e, f, g) + h + ss1 + w[j]

		d = c
		c = rotl32(b, 9)
		b = a
		a = tt1
		h = g
		g = rotl32(f, 19)
		f = e
		e = tt2 ^ rotl32(tt2, 9) ^ rotl32(tt2, 17)
	}

	reg[0] ^= a
	reg[1] ^= b
	reg[2] ^= c
	reg[3] ^= d
	reg[4] ^= e
	reg[5] ^= f
	reg[6] ^= g
	reg[7] ^= h
}

// sm3Sum 计算 SM3 摘要（32 字节）。
func sm3Sum(data []byte) []byte {
	reg := sm3IV
	remaining := data

	for len(remaining) >= 64 {
		sm3Compress(&reg, remaining[:64])
		remaining = remaining[64:]
	}

	buf := make([]byte, 0, 64)
	buf = append(buf, remaining...)
	buf = append(buf, 0x80)
	for len(buf)%64 != 56 {
		buf = append(buf, 0)
	}
	bitLength := uint64(len(data)) * 8
	buf = append(buf,
		byte(bitLength>>56), byte(bitLength>>48), byte(bitLength>>40), byte(bitLength>>32),
		byte(bitLength>>24), byte(bitLength>>16), byte(bitLength>>8), byte(bitLength))

	for i := 0; i < len(buf); i += 64 {
		sm3Compress(&reg, buf[i:i+64])
	}

	out := make([]byte, 0, 32)
	for _, v := range reg {
		out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
	}
	return out
}

/* ----------------------------------------------------------- RC4 与编码 */

// rc4EncryptUTF16 按 UTF-16 码元低 8 位执行 RC4 加密（用于 UA 摘要）。
func rc4EncryptUTF16(plaintext []uint16, key []byte) []byte {
	if len(key) == 0 {
		return nil
	}
	var s [256]byte
	for i := range s {
		s[i] = byte(i)
	}
	j := 0
	for i := 0; i < 256; i++ {
		j = (j + int(s[i]) + int(key[i%len(key)])) % 256
		s[i], s[j] = s[j], s[i]
	}

	out := make([]byte, 0, len(plaintext))
	i := 0
	j = 0
	for _, ch := range plaintext {
		i = (i + 1) % 256
		j = (j + int(s[i])) % 256
		s[i], s[j] = s[j], s[i]
		k := s[(int(s[i])+int(s[j]))%256]
		out = append(out, byte(ch&0xff)^k)
	}
	return out
}

const (
	// abogusAlphabet 是 a_bogus 输出的主字母表（64 字符）。
	abogusAlphabet = "Dkdpgh2ZmsQB80/MfvV36XI1R45-WUAlEixNLwoqYTOPuzKFjJnry79HbGcaStCe"
	// abogusUAAlphabet 是 UA 摘要编码使用的第二字母表（64 字符）。
	abogusUAAlphabet = "ckdp1h4ZKsUB80/Mfvw36XIgR25+WQAlEi7NLboqYTOPuzmFjJnryx9HVGDaStCe"
)

// abogusBase64Encode 将每个码元按 8 位展开、补 0 到 6 的倍数并按自定义字母表映射。
func abogusBase64Encode(input []uint16, alphabet string) string {
	var binaryBuf strings.Builder
	binaryBuf.Grow(len(input) * 8)
	for _, c := range input {
		b := c & 0xff
		for k := 7; k >= 0; k-- {
			binaryBuf.WriteByte('0' + byte((b>>k)&1))
		}
	}
	padLen := (6 - binaryBuf.Len()%6) % 6
	if padLen > 0 {
		binaryBuf.WriteString(strings.Repeat("0", padLen))
	}
	bitsStr := binaryBuf.String()

	var out strings.Builder
	out.Grow(len(bitsStr)/6 + 2)
	for i := 0; i < len(bitsStr); i += 6 {
		var idx int
		for k := 0; k < 6; k++ {
			idx <<= 1
			if bitsStr[i+k] == '1' {
				idx |= 1
			}
		}
		out.WriteByte(alphabet[idx])
	}
	if padLen/2 > 0 {
		out.WriteString(strings.Repeat("=", padLen/2))
	}
	return out.String()
}

// abogusEncode 按 3→4 字节组与尾部提前中断规则做自定义 base64 编码，并补 '=' 至 4 的倍数。
func abogusEncode(bytesStr []uint16, alphabet string) string {
	shifts := [4]uint{18, 12, 6, 0}
	masks := [4]uint32{0xFC0000, 0x03F000, 0x0FC0, 0x3F}

	nLen := len(bytesStr)
	var out strings.Builder
	out.Grow((nLen/3)*4 + 4)

	for i := 0; i < nLen; i += 3 {
		var n uint32
		if i+2 < nLen {
			n = uint32(bytesStr[i])<<16 | uint32(bytesStr[i+1])<<8 | uint32(bytesStr[i+2])
		} else if i+1 < nLen {
			n = uint32(bytesStr[i])<<16 | uint32(bytesStr[i+1])<<8
		} else {
			n = uint32(bytesStr[i]) << 16
		}
		for j := 0; j < 4; j++ {
			if shifts[j] == 6 && i+1 >= nLen {
				break
			}
			if shifts[j] == 0 && i+2 >= nLen {
				break
			}
			out.WriteByte(alphabet[(n&masks[j])>>shifts[j]])
		}
	}
	if rem := (4 - out.Len()%4) % 4; rem > 0 {
		out.WriteString(strings.Repeat("=", rem))
	}
	return out.String()
}

/* ----------------------------------------------------- 置换表与随机前缀 */

// abogusBigArray 是 SM3/a_bogus 字节混淆用的 256 项置换表（每次调用拷贝副本）。
var abogusBigArray = [256]byte{
	121, 243, 55, 234, 103, 36, 47, 228, 30, 231, 106, 6,
	115, 95, 78, 101, 250, 207, 198, 50, 139, 227, 220, 105,
	97, 143, 34, 28, 194, 215, 18, 100, 159, 160, 43, 8,
	169, 217, 180, 120, 247, 45, 90, 11, 27, 197, 46, 3,
	84, 72, 5, 68, 62, 56, 221, 75, 144, 79, 73, 161,
	178, 81, 64, 187, 134, 117, 186, 118, 16, 241, 130, 71,
	89, 147, 122, 129, 65, 40, 88, 150, 110, 219, 199, 255,
	181, 254, 48, 4, 195, 248, 208, 32, 116, 167, 69, 201,
	17, 124, 125, 104, 96, 83, 80, 127, 236, 108, 154, 126,
	204, 15, 20, 135, 112, 158, 13, 1, 188, 164, 210, 237,
	222, 98, 212, 77, 253, 42, 170, 202, 26, 22, 29, 182,
	251, 10, 173, 152, 58, 138, 54, 141, 185, 33, 157, 31,
	252, 132, 233, 235, 102, 196, 191, 223, 240, 148, 39, 123,
	92, 82, 128, 109, 57, 24, 38, 113, 209, 245, 2, 119,
	153, 229, 189, 214, 230, 174, 232, 63, 52, 205, 86, 140,
	66, 175, 111, 171, 246, 133, 238, 193, 99, 60, 74, 91,
	225, 51, 76, 37, 145, 211, 166, 151, 213, 206, 0, 200,
	244, 176, 218, 44, 184, 172, 49, 216, 93, 168, 53, 21,
	183, 41, 67, 85, 224, 155, 226, 242, 87, 177, 146, 70,
	190, 12, 162, 19, 137, 114, 25, 165, 163, 192, 23, 59,
	9, 94, 179, 107, 35, 7, 142, 131, 239, 203, 149, 136,
	61, 249, 14, 156,
}

var abogusSortIndex = [44]int{
	18, 20, 52, 26, 30, 34, 58, 38, 40, 53, 42, 21,
	27, 54, 55, 31, 35, 57, 39, 41, 43, 22, 28, 32,
	60, 36, 23, 29, 33, 37, 44, 45, 59, 46, 47, 48,
	49, 50, 24, 25, 65, 66, 70, 71,
}

var abogusSortIndex2 = [44]int{
	18, 20, 26, 30, 34, 38, 40, 42,
	21, 27, 31, 35, 39, 41, 43, 22,
	28, 32, 36, 23, 29, 33, 37, 44,
	45, 46, 47, 48, 49, 50, 24, 25,
	52, 53, 54, 55, 57, 58, 59, 60,
	65, 66, 70, 71,
}

const (
	abogusDefaultBrowserFP = "1920|1080|1920|1040|0|30|0|0|1920|1080|1920|1040|1920|1080|24|24|Win32"
	abogusDefaultSalt      = "cus"
	abogusDefaultAID       = uint32(6383)
	abogusDefaultPageID    = uint32(0)
)

var (
	abogusUAKey          = [3]byte{0, 1, 14}
	abogusDefaultOptions = [3]uint32{0, 1, 14}
)

// jsShiftRight 对齐上游参考实现：先截断到 32 位再逻辑右移（n >= 32 时恒为 0）。
// 不要改为 (val >> n) & 0xFF，该行为已通过真实 web/enter 签名校验。
func jsShiftRight(val uint64, n uint) uint64 {
	return (val & 0xFFFFFFFF) >> n
}

func abogusRandomPrefix(nextRand func() uint32) []uint16 {
	out := make([]uint16, 0, 12)
	for i := 0; i < 3; i++ {
		rd := nextRand() % 10000
		lo := rd & 255
		hi := uint32(jsShiftRight(uint64(rd), 8)) & 255
		out = append(out,
			uint16((lo&170)|1),
			uint16((lo&85)|2),
			uint16((hi&170)|5),
			uint16((hi&85)|40),
		)
	}
	return out
}

func cryptoRandBelow10000() uint32 {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return uint32(time.Now().UnixNano() % 10000)
	}
	return binary.LittleEndian.Uint32(buf[:]) % 10000
}

// transformBytes 使用置换表对码元序列原地混淆。
func transformBytes(bytesList []uint16, big *[256]byte) []uint16 {
	const tableLen = 256
	out := make([]uint16, 0, len(bytesList))

	indexB := int(big[1])
	initialValue := 0
	valueE := 0

	for index, ch := range bytesList {
		var sumInitial int
		if index == 0 {
			initialValue = int(big[indexB])
			sumInitial = indexB + initialValue
			big[1] = byte(initialValue)
			big[indexB] = byte(indexB)
		} else {
			sumInitial = initialValue + valueE
		}

		sumInitial %= tableLen
		valueF := int(big[sumInitial])
		out = append(out, ch^uint16(valueF))

		slot := (index + 2) % tableLen
		valueE = int(big[slot])
		sumInitial = (indexB + valueE) % tableLen
		initialValue = int(big[sumInitial])
		big[sumInitial] = big[slot]
		big[slot] = byte(initialValue)
		indexB = sumInitial
	}
	return out
}

/* ------------------------------------------------------------ 主体拼装 */

func abogusDoubleSM3(input, salt string) []byte {
	first := sm3Sum([]byte(input + salt))
	return sm3Sum(first)
}

func abogusUADigest(userAgent string) []byte {
	uaUnits := utf16.Encode([]rune(userAgent))
	encrypted := rc4EncryptUTF16(uaUnits, abogusUAKey[:])
	encUnits := make([]uint16, len(encrypted))
	for i, b := range encrypted {
		encUnits[i] = uint16(b)
	}
	encoded := abogusBase64Encode(encUnits, abogusUAAlphabet)
	return sm3Sum([]byte(encoded))
}

func abogusXorChecksum(d *[72]uint32) uint16 {
	var xor uint32
	for i, idx := range abogusSortIndex2 {
		if i == 0 {
			xor = d[idx]
		} else {
			xor ^= d[idx]
		}
	}
	return uint16(xor)
}

func abogusBuildDir(params, body, userAgent, browserFP string, startMS uint64) [72]uint32 {
	var d [72]uint32
	d[8] = 3
	d[18] = 44

	d[20] = uint32((startMS >> 24) & 255)
	d[21] = uint32((startMS >> 16) & 255)
	d[22] = uint32((startMS >> 8) & 255)
	d[23] = uint32(startMS & 255)
	d[24] = uint32(jsShiftRight(startMS, 32))
	d[25] = uint32(jsShiftRight(startMS, 40))

	d[26] = (abogusDefaultOptions[0] >> 24) & 255
	d[27] = (abogusDefaultOptions[0] >> 16) & 255
	d[28] = (abogusDefaultOptions[0] >> 8) & 255
	d[29] = abogusDefaultOptions[0] & 255

	d[30] = (abogusDefaultOptions[1] / 256) & 255
	d[31] = (abogusDefaultOptions[1] % 256) & 255
	d[32] = (abogusDefaultOptions[1] >> 24) & 255
	d[33] = (abogusDefaultOptions[1] >> 16) & 255

	d[34] = (abogusDefaultOptions[2] >> 24) & 255
	d[35] = (abogusDefaultOptions[2] >> 16) & 255
	d[36] = (abogusDefaultOptions[2] >> 8) & 255
	d[37] = abogusDefaultOptions[2] & 255

	array1 := abogusDoubleSM3(params, abogusDefaultSalt)
	array2 := abogusDoubleSM3(body, abogusDefaultSalt)
	array3 := abogusUADigest(userAgent)

	d[38] = uint32(array1[21])
	d[39] = uint32(array1[22])
	d[40] = uint32(array2[21])
	d[41] = uint32(array2[22])
	d[42] = uint32(array3[23])
	d[43] = uint32(array3[24])

	fpLen := uint32(len(utf16.Encode([]rune(browserFP))))
	d[64] = fpLen
	d[65] = fpLen & 255
	d[66] = (fpLen >> 8) & 255
	return d
}

func abogusSortedValues(d [72]uint32, endMS uint64, pageID, aid uint32, browserFP string) []uint16 {
	d[44] = uint32((endMS >> 24) & 255)
	d[45] = uint32((endMS >> 16) & 255)
	d[46] = uint32((endMS >> 8) & 255)
	d[47] = uint32(endMS & 255)
	d[48] = d[8]
	d[49] = uint32(jsShiftRight(endMS, 32))
	d[50] = uint32(jsShiftRight(endMS, 40))

	d[51] = (pageID >> 24) & 255
	d[52] = (pageID >> 16) & 255
	d[53] = (pageID >> 8) & 255
	d[54] = pageID & 255
	d[55] = pageID

	d[56] = aid
	d[57] = aid & 255
	d[58] = (aid >> 8) & 255
	d[59] = (aid >> 16) & 255
	d[60] = (aid >> 24) & 255

	fpUnits := utf16.Encode([]rune(browserFP))
	out := make([]uint16, 0, len(abogusSortIndex)+len(fpUnits)+1)
	for _, idx := range abogusSortIndex {
		out = append(out, uint16(d[idx]))
	}
	out = append(out, fpUnits...)
	out = append(out, abogusXorChecksum(&d))
	return out
}

func generateABogusWith(query, body, userAgent, browserFP string, startMS, endMS uint64, nextRand func() uint32) string {
	if userAgent == "" {
		userAgent = desktopUA
	}
	if browserFP == "" {
		browserFP = abogusDefaultBrowserFP
	}
	dir := abogusBuildDir(query, body, userAgent, browserFP, startMS)
	sorted := abogusSortedValues(dir, endMS, abogusDefaultPageID, abogusDefaultAID, browserFP)
	big := abogusBigArray
	plain := abogusRandomPrefix(nextRand)
	plain = append(plain, transformBytes(sorted, &big)...)
	return abogusEncode(plain, abogusAlphabet)
}

// GenerateABogus 生成 a_bogus 签名值（不含 "a_bogus=" 前缀）。
//
// query 是 URL 上除 a_bogus 之外的全部参数串（已 urlencode 的原始顺序），
// userAgent 必须与请求头一致，否则签名校验不过。
func GenerateABogus(query, userAgent string) string {
	startMS := uint64(time.Now().UnixMilli())
	endMS := uint64(time.Now().UnixMilli())
	return generateABogusWith(query, "", userAgent, abogusDefaultBrowserFP, startMS, endMS, cryptoRandBelow10000)
}
