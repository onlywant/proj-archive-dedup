package parsedstore

// Fingerprint 存储文档的离线指纹，供查重快速召回与精排使用。
// 该结构体序列化为 JSON 写入 sidecar 文件（fingerprint_path）。
type Fingerprint struct {
	// DocSimhash 文档级 64-bit SimHash（按字 3-gram + 频率加权）。
	DocSimhash uint64 `json:"doc_simhash"`
	// MinHashSig 128 个 uint64 的 MinHash 签名（基于字 5-shingle Jaccard 估计）。
	MinHashSig []uint64 `json:"minhash_sig"`
	// Paragraphs 预切分的段落指纹，用于精排阶段 trigram 倒排。
	Paragraphs []ParaFingerprint `json:"paragraphs"`
}

// ParaFingerprint 单段落指纹。
type ParaFingerprint struct {
	Text       string   `json:"text"`
	PageNumber int      `json:"page"`
	Length     int      `json:"length"`    // rune 数
	Simhash    uint64   `json:"simhash"`
	Trigrams   []string `json:"trigrams"`  // 去重后的 3-gram 列表（用于构建倒排）
}

// DF 条目，存储某 trigram 在语料中出现的文件数，用于 TF-IDF 加权。
type DFEntry struct {
	Trigram string `json:"trigram"`
	DF      int    `json:"df"`
}
