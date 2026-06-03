package fingerprint

import (
	"math"
	"sort"

	"gov-research-archive-dedup/backend/internal/services/parsedstore"
)

// ============================================================================
// TF-IDF cosine（char 3-gram）
// ============================================================================

// TFIDFCosine 计算 query 和 corpus 的 char 3-gram TF-IDF cosine 相似度。
// idf 是语料级 DF 表：trigram → DF（出现该 trigram 的文档数）；
// corpusN 是语料文档总数（用于 IDF = log(N/DF+1)）。
// 若 idf 为空或 corpusN = 0，退化为 TF cosine（无 IDF 加权）。
func TFIDFCosine(queryText, corpusText string, idf map[string]int, corpusN int) float64 {
	queryTF := trigramFreq(queryText)
	corpusTF := trigramFreq(corpusText)
	if len(queryTF) == 0 || len(corpusTF) == 0 {
		return 0
	}
	idfFn := func(tg string) float64 {
		if corpusN <= 0 || len(idf) == 0 {
			return 1
		}
		df := idf[tg]
		if df <= 0 {
			df = 1
		}
		return math.Log(float64(corpusN)/float64(df) + 1)
	}
	// query 向量（TF-IDF 加权）
	qVec := make(map[string]float64, len(queryTF))
	for tg, tf := range queryTF {
		qVec[tg] = tf * idfFn(tg)
	}
	// corpus 向量
	cVec := make(map[string]float64, len(corpusTF))
	for tg, tf := range corpusTF {
		cVec[tg] = tf * idfFn(tg)
	}
	return cosineSim(qVec, cVec)
}

func cosineSim(a, b map[string]float64) float64 {
	dot, normA, normB := 0.0, 0.0, 0.0
	for k, va := range a {
		normA += va * va
		if vb, ok := b[k]; ok {
			dot += va * vb
		}
	}
	for _, vb := range b {
		normB += vb * vb
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}

// ============================================================================
// BM25（char 3-gram tokenizer）
// ============================================================================

// BM25Scorer 对一组预处理的文档向量做单次 query BM25 评分。
// 构建时传入全语料，调用 Score(queryText) 返回每份文档的评分切片。
type BM25Scorer struct {
	// avgdl 平均文档长度（trigram 数）
	avgdl float64
	// df map[trigram] → DF
	df map[string]int
	// N 文档总数
	N int
	// corpus 每份文档的 TF map
	corpus []map[string]float64
}

const (
	bm25K1 = 1.5
	bm25B  = 0.75
)

// NewBM25 构建 BM25Scorer。texts 是所有 corpus 文本（顺序与 Score 返回对齐）。
func NewBM25(texts []string) *BM25Scorer {
	sc := &BM25Scorer{
		N:      len(texts),
		df:     make(map[string]int, 4096),
		corpus: make([]map[string]float64, len(texts)),
	}
	totalLen := 0.0
	for i, t := range texts {
		tf := trigramFreq(t)
		sc.corpus[i] = tf
		totalLen += float64(len(tf))
		for tg := range tf {
			sc.df[tg]++
		}
	}
	if sc.N > 0 {
		sc.avgdl = totalLen / float64(sc.N)
	}
	return sc
}

// Score 返回 queryText 对每份 corpus 文档的 BM25 评分（min-max 归一化到 [0,1]）。
func (sc *BM25Scorer) Score(queryText string) []float64 {
	queryTF := trigramFreq(queryText)
	scores := make([]float64, sc.N)
	for i, docTF := range sc.corpus {
		docLen := float64(len(docTF))
		s := 0.0
		for tg, qtf := range queryTF {
			df := float64(sc.df[tg])
			if df == 0 {
				continue
			}
			idf := math.Log((float64(sc.N)-df+0.5)/(df+0.5) + 1)
			dtf := docTF[tg]
			_ = qtf // BM25 不使用 query TF，仅用于遍历 query 词
			numerator := dtf * (bm25K1 + 1)
			denom := dtf + bm25K1*(1-bm25B+bm25B*docLen/max64(sc.avgdl, 1))
			s += idf * numerator / denom
		}
		scores[i] = s
	}
	return minMaxNormalize(scores)
}

// ============================================================================
// 三路融合评分
// ============================================================================

// CombinedCoarseScore 计算 TF-IDF cosine + BM25 + MinHash Jaccard 融合评分。
// 各路权重：0.4 * tfidf + 0.3 * bm25 + 0.3 * minhash
func CombinedCoarseScore(
	queryText string,
	queryFP parsedstore.Fingerprint,
	corpusTexts []string,
	corpusFPs []parsedstore.Fingerprint,
	idf map[string]int,
	corpusN int,
) []float64 {
	n := len(corpusTexts)
	if n == 0 {
		return nil
	}

	// TF-IDF cosine（串行，每份文档独立计算）
	tfidfScores := make([]float64, n)
	for i, ct := range corpusTexts {
		tfidfScores[i] = TFIDFCosine(queryText, ct, idf, corpusN)
	}

	// BM25（批量构建 scorer）
	bm25 := NewBM25(corpusTexts)
	bm25Scores := bm25.Score(queryText)

	// MinHash Jaccard
	mhScores := make([]float64, n)
	for i, fp := range corpusFPs {
		if queryFP.DocSimhash != 0 && fp.DocSimhash != 0 {
			mhScores[i] = EstimateJaccard(queryFP.MinHashSig, fp.MinHashSig)
		}
	}

	combined := make([]float64, n)
	for i := range combined {
		combined[i] = 0.4*tfidfScores[i] + 0.3*bm25Scores[i] + 0.3*mhScores[i]
	}
	return combined
}

// ============================================================================
// 工具
// ============================================================================

func minMaxNormalize(values []float64) []float64 {
	if len(values) == 0 {
		return values
	}
	minV, maxV := values[0], values[0]
	for _, v := range values[1:] {
		if v < minV {
			minV = v
		}
		if v > maxV {
			maxV = v
		}
	}
	out := make([]float64, len(values))
	if math.Abs(maxV-minV) < 1e-12 {
		if maxV > 0 {
			for i := range out {
				out[i] = 1
			}
		}
		return out
	}
	for i, v := range values {
		out[i] = (v - minV) / (maxV - minV)
	}
	return out
}

// BuildIDF 根据一组文档计算 trigram DF 表，供 TFIDFCosine 使用。
func BuildIDF(texts []string) (map[string]int, int) {
	df := make(map[string]int, 4096)
	for _, t := range texts {
		seen := make(map[string]struct{}, 64)
		for tg := range trigramFreq(t) {
			if _, ok := seen[tg]; !ok {
				seen[tg] = struct{}{}
				df[tg]++
			}
		}
	}
	return df, len(texts)
}

// SortedTopK 返回 scores 中最高的 k 个下标（降序）。
func SortedTopK(scores []float64, k int) []int {
	type scoreIdx struct {
		idx   int
		score float64
	}
	pairs := make([]scoreIdx, len(scores))
	for i, s := range scores {
		pairs[i] = scoreIdx{idx: i, score: s}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].score > pairs[j].score })
	if k > len(pairs) {
		k = len(pairs)
	}
	result := make([]int, k)
	for i := range result {
		result[i] = pairs[i].idx
	}
	return result
}

func max64(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
