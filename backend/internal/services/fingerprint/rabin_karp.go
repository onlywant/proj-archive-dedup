package fingerprint

// RabinKarpLCS 用 Rabin-Karp + 二分长度在 O((n+m)*log(min(n,m))) 时间内
// 求字符序列 a、b 的最长公共子串长度。
// 对于中文文档的段落（通常 100-500 rune），比 O(n*m) DP 快约 10-50 倍。
func RabinKarpLCS(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	lo, hi := 0, min(len(a), len(b))
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if hasCommonSubstring(a, b, mid) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// RabinKarpLCSStr 对字符串封装版本。
func RabinKarpLCSStr(a, b string) int {
	return RabinKarpLCS([]rune(a), []rune(b))
}

// hasCommonSubstring 检查 a、b 是否有长度 ≥ length 的公共子串（Rabin-Karp 滚动哈希）。
func hasCommonSubstring(a, b []rune, length int) bool {
	if length == 0 {
		return true
	}
	if len(a) < length || len(b) < length {
		return false
	}
	const (
		base  uint64 = 131
		mod   uint64 = 1_000_000_007
		mod2  uint64 = 998_244_353
	)
	// 计算 base^(length-1) % mod，用于滚动。
	pow1 := uint64(1)
	pow2 := uint64(1)
	for i := 0; i < length-1; i++ {
		pow1 = pow1 * base % mod
		pow2 = pow2 * base % mod2
	}
	// 计算 a 的所有长度为 length 的子串哈希，存入 set。
	type hashPair struct{ h1, h2 uint64 }
	hashes := make(map[hashPair]struct{}, len(a)-length+1)
	var h1, h2 uint64
	for i := 0; i < length; i++ {
		h1 = (h1*base + uint64(a[i])) % mod
		h2 = (h2*base + uint64(a[i])) % mod2
	}
	hashes[hashPair{h1, h2}] = struct{}{}
	for i := length; i < len(a); i++ {
		h1 = (h1 - uint64(a[i-length])*pow1%mod + mod) % mod
		h1 = (h1*base + uint64(a[i])) % mod
		h2 = (h2 - uint64(a[i-length])*pow2%mod2 + mod2) % mod2
		h2 = (h2*base + uint64(a[i])) % mod2
		hashes[hashPair{h1, h2}] = struct{}{}
	}
	// 在 b 中滚动并查 set。
	h1, h2 = 0, 0
	for i := 0; i < length; i++ {
		h1 = (h1*base + uint64(b[i])) % mod
		h2 = (h2*base + uint64(b[i])) % mod2
	}
	if _, ok := hashes[hashPair{h1, h2}]; ok {
		return true
	}
	for i := length; i < len(b); i++ {
		h1 = (h1 - uint64(b[i-length])*pow1%mod + mod) % mod
		h1 = (h1*base + uint64(b[i])) % mod
		h2 = (h2 - uint64(b[i-length])*pow2%mod2 + mod2) % mod2
		h2 = (h2*base + uint64(b[i])) % mod2
		if _, ok := hashes[hashPair{h1, h2}]; ok {
			return true
		}
	}
	return false
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
