// Package fingerprint 提供文档指纹计算：SimHash、MinHash（MinHash-LSH 召回用）
// 以及段落级 trigram 指纹（倒排精排用）。
// 所有函数均是纯计算，不依赖 I/O。
package fingerprint

import (
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"gov-research-archive-dedup/backend/internal/services/parsedstore"
)

const (
	minHashSigLen   = 128
	minParagraphLen = 25 // rune 数，短于此的段落不进入指纹
	longParagraphLen = 220
	longSentenceLen  = 80
	windowSize       = 60
	windowStep       = 20
)

// ============================================================================
// 公共入口
// ============================================================================

// ComputeDocument 对整篇文档计算指纹（SimHash + MinHash + 段落指纹列表）。
// paragraphs 来自 ParsedDocument 的 PageTexts，已按页切分。
func ComputeDocument(pageTexts []string) parsedstore.Fingerprint {
	allParas := splitParagraphsFromPages(pageTexts)

	// 文档级 SimHash（基于全文 trigram 频率）
	docSimhash := computeSimhash(allParas)

	// 文档级 MinHash（基于全文 5-shingle 集合）
	allText := concatParas(allParas)
	minHashSig := computeMinHash(shingles5(allText), minHashSigLen)

	// 段落级指纹
	paraFPs := make([]parsedstore.ParaFingerprint, 0, len(allParas))
	for _, p := range allParas {
		tgs := trigramSet(p.text)
		paraFPs = append(paraFPs, parsedstore.ParaFingerprint{
			Text:       p.text,
			PageNumber: p.page,
			Length:     len([]rune(p.text)),
			Simhash:    simhashStr(p.text),
			Trigrams:   setToSlice(tgs),
		})
	}

	return parsedstore.Fingerprint{
		DocSimhash: docSimhash,
		MinHashSig: minHashSig,
		Paragraphs: paraFPs,
	}
}

// HammingDistance 计算两个 64-bit SimHash 的汉明距离。
func HammingDistance(a, b uint64) int {
	return bits.OnesCount64(a ^ b)
}

// EstimateJaccard 用 MinHash 签名估计 Jaccard 相似度。
func EstimateJaccard(sigA, sigB []uint64) float64 {
	if len(sigA) == 0 || len(sigB) == 0 {
		return 0
	}
	n := len(sigA)
	if len(sigB) < n {
		n = len(sigB)
	}
	matches := 0
	for i := 0; i < n; i++ {
		if sigA[i] == sigB[i] {
			matches++
		}
	}
	return float64(matches) / float64(n)
}

// BuildTrigramIndex 对一组段落指纹构建 trigram → 段落下标 的倒排索引。
func BuildTrigramIndex(paras []parsedstore.ParaFingerprint) map[string][]int {
	idx := make(map[string][]int, len(paras)*20)
	for i, p := range paras {
		for _, tg := range p.Trigrams {
			idx[tg] = append(idx[tg], i)
		}
	}
	return idx
}

// CandidateParas 返回与 query 段落共享 ≥ minHits 个 trigram 的候选段落下标（去重排序）。
func CandidateParas(queryTrigrams []string, index map[string][]int, minHits int) []int {
	counts := make(map[int]int, 32)
	for _, tg := range queryTrigrams {
		for _, idx := range index[tg] {
			counts[idx]++
		}
	}
	result := make([]int, 0, len(counts))
	for idx, cnt := range counts {
		if cnt >= minHits {
			result = append(result, idx)
		}
	}
	sort.Ints(result)
	return result
}

// TrigramSetFromText 对外暴露：对文本计算 trigram slice（用于 query 段落的倒排查询）。
func TrigramSetFromText(text string) []string {
	return setToSlice(trigramSet(text))
}

// ============================================================================
// SimHash
// ============================================================================

// simhashStr 对单段文本计算 64-bit SimHash（trigram 频率加权）。
func simhashStr(text string) uint64 {
	return simhashWeighted(trigramFreq(text))
}

// computeSimhash 对多段段落计算文档级 SimHash（累加各段 trigram 频率）。
func computeSimhash(paras []paraUnit) uint64 {
	combined := make(map[string]float64, 1024)
	for _, p := range paras {
		for tg, freq := range trigramFreq(p.text) {
			combined[tg] += freq
		}
	}
	return simhashWeighted(combined)
}

func simhashWeighted(freq map[string]float64) uint64 {
	v := [64]float64{}
	for token, weight := range freq {
		h := fnv64a(token)
		for i := 0; i < 64; i++ {
			if (h>>uint(i))&1 == 1 {
				v[i] += weight
			} else {
				v[i] -= weight
			}
		}
	}
	var fingerprint uint64
	for i := 0; i < 64; i++ {
		if v[i] >= 0 {
			fingerprint |= 1 << uint(i)
		}
	}
	return fingerprint
}

// ============================================================================
// MinHash
// ============================================================================

// computeMinHash 对一组元素（字符串集合）计算 k 个 MinHash 值。
// 使用 k 个独立线性哈希函数 h_i(x) = (a_i * fnv64a(x) + b_i) mod prime。
func computeMinHash(elements []string, k int) []uint64 {
	if len(elements) == 0 {
		return make([]uint64, k)
	}
	sig := make([]uint64, k)
	const prime = 0xFFFFFFFFFFFFFFC5 // 最大的 64-bit 质数
	for i := range sig {
		sig[i] = ^uint64(0) // MaxUint64
	}
	for _, elem := range elements {
		h := fnv64a(elem)
		for i := 0; i < k; i++ {
			a := hashSeed[i*2]
			b := hashSeed[i*2+1]
			// 避免 128-bit 溢出：手动做 modular multiplication
			val := mulmod64(a, h, prime) + b
			if val < sig[i] {
				sig[i] = val
			}
		}
	}
	return sig
}

// mulmod64 计算 (a * b) % m，避免 uint64 溢出（使用 bits.Mul64）。
func mulmod64(a, b, m uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	_, r := bits.Div64(hi, lo, m)
	return r
}

// shingles5 对文本生成 5-shingle（连续 5 个字符）的去重集合（字符级）。
func shingles5(text string) []string {
	runes := []rune(stripWhitespace(text))
	if len(runes) < 5 {
		if len(runes) == 0 {
			return nil
		}
		return []string{string(runes)}
	}
	seen := make(map[string]struct{}, len(runes))
	out := make([]string, 0, len(runes))
	for i := 0; i <= len(runes)-5; i++ {
		s := string(runes[i : i+5])
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// hashSeed 256 个 uint64 伪随机数（用于 MinHash 的 a/b 系数）。
// 由固定种子 LCG 生成，确保跨进程一致性。
var hashSeed = func() []uint64 {
	seeds := make([]uint64, 512)
	x := uint64(0x9e3779b97f4a7c15)
	for i := range seeds {
		x = x*6364136223846793005 + 1442695040888963407
		seeds[i] = x
	}
	return seeds
}()

// ============================================================================
// trigram / 字频 工具
// ============================================================================

func trigramSet(text string) map[string]struct{} {
	runes := []rune(stripWhitespace(text))
	if len(runes) < 3 {
		if len(runes) == 0 {
			return map[string]struct{}{}
		}
		return map[string]struct{}{string(runes): {}}
	}
	out := make(map[string]struct{}, len(runes)-2)
	for i := 0; i <= len(runes)-3; i++ {
		out[string(runes[i:i+3])] = struct{}{}
	}
	return out
}

func trigramFreq(text string) map[string]float64 {
	runes := []rune(stripWhitespace(text))
	if len(runes) < 3 {
		if len(runes) == 0 {
			return map[string]float64{}
		}
		return map[string]float64{string(runes): 1}
	}
	out := make(map[string]float64, len(runes)-2)
	for i := 0; i <= len(runes)-3; i++ {
		out[string(runes[i:i+3])]++
	}
	return out
}

func setToSlice(s map[string]struct{}) []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ============================================================================
// 段落切分（与 duplicate/service.go 逻辑一致，抽取到此处复用）
// ============================================================================

type paraUnit struct {
	text string
	page int
}

var (
	lineSplitRe      = regexp.MustCompile(`[\n\r]+`)
	paragraphSplitRe = regexp.MustCompile(`\n\s*\n+`)
	inlineSplitRe    = regexp.MustCompile(`[。！？；;!?：:]`)
	wsRe             = regexp.MustCompile(`\s+`)
)

func splitParagraphsFromPages(pageTexts []string) []paraUnit {
	var out []paraUnit
	for pageIdx, pageText := range pageTexts {
		for _, s := range splitComparableBlocks(pageText) {
			cleaned := wsRe.ReplaceAllString(s, "")
			if len([]rune(cleaned)) < minParagraphLen {
				continue
			}
			if isTemplateNoise(cleaned) {
				continue
			}
			out = append(out, paraUnit{text: cleaned, page: pageIdx + 1})
		}
	}
	return out
}

func splitComparableBlocks(text string) []string {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	paragraphs := paragraphSplitRe.Split(text, -1)
	if len(paragraphs) == 1 {
		paragraphs = lineSplitRe.Split(text, -1)
	}
	var out []string
	for _, paragraph := range paragraphs {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph == "" {
			continue
		}
		if len([]rune(wsRe.ReplaceAllString(paragraph, ""))) <= longParagraphLen {
			out = append(out, paragraph)
			continue
		}
		for _, sentence := range splitNaturalSentences(paragraph) {
			sentence = strings.TrimSpace(sentence)
			if sentence == "" {
				continue
			}
			if len([]rune(wsRe.ReplaceAllString(sentence, ""))) <= longSentenceLen {
				out = append(out, sentence)
				continue
			}
			out = append(out, splitLongSentence(sentence)...)
		}
	}
	return out
}

func splitNaturalSentences(text string) []string {
	lines := lineSplitRe.Split(text, -1)
	var out []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		sentences := inlineSplitRe.Split(line, -1)
		if len(sentences) == 1 {
			out = append(out, line)
			continue
		}
		for _, sentence := range sentences {
			sentence = strings.TrimSpace(sentence)
			if sentence != "" {
				out = append(out, sentence)
			}
		}
	}
	return out
}

func splitLongSentence(text string) []string {
	runes := []rune(wsRe.ReplaceAllString(text, ""))
	if len(runes) <= windowSize {
		return []string{string(runes)}
	}
	out := make([]string, 0, (len(runes)/windowStep)+1)
	for start := 0; start < len(runes); start += windowStep {
		end := start + windowSize
		if end > len(runes) {
			end = len(runes)
		}
		window := strings.TrimSpace(string(runes[start:end]))
		if len([]rune(window)) >= minParagraphLen {
			out = append(out, window)
		}
		if end == len(runes) {
			break
		}
	}
	return out
}

func isTemplateNoise(text string) bool {
	for _, p := range []string{"目录", "附件", "联系人", "联系电话", "单位盖章", "年月日", "页眉", "页脚"} {
		if strings.Contains(text, p) {
			return true
		}
	}
	runes := []rune(text)
	digits := 0
	for _, ch := range runes {
		if unicode.IsDigit(ch) {
			digits++
		}
	}
	return float64(digits)/float64(max(len(runes), 1)) > 0.35
}

func concatParas(paras []paraUnit) string {
	var b strings.Builder
	for _, p := range paras {
		b.WriteString(p.text)
	}
	return b.String()
}

func stripWhitespace(text string) string {
	return wsRe.ReplaceAllString(text, "")
}

// ============================================================================
// 哈希工具
// ============================================================================

// fnv64a FNV-1a 64-bit 哈希，无依赖纯计算。
func fnv64a(s string) uint64 {
	const (
		offset uint64 = 14695981039346656037
		prime  uint64 = 1099511628211
	)
	h := offset
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return h
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
