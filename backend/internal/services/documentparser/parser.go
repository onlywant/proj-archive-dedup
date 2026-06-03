package documentparser

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	pdf "github.com/ledongthuc/pdf"
)

const maxParagraphRunes = 1200

// ParsedDocument 是统一解析结果。
type ParsedDocument struct {
	Text      string
	PageCount int
	PageTexts []string
	Engine    string
	OCRUsed   bool
}

type ParseDiagnostics struct {
	NormalizedChars int
	TotalLines       int
	GarbledLines     int
	GarbledRate      float64
	NonEmptyPages    int
	PageCharCounts   []int
}

// ErrRequiresOCR 表示 PDF 中没有可提取文本，需要 OCR。
var ErrRequiresOCR = errors.New("PDF 未提取到可用文本，当前实例需要 OCR")

func ParseDocument(filePath, extension string) (ParsedDocument, error) {
	switch strings.ToLower(extension) {
	case ".docx":
		return parseDocx(filePath)
	case ".doc":
		return ParsedDocument{}, fmt.Errorf("传统 .doc 文件需要转换为 .docx 后再上传")
	case ".pdf":
		return parsePDF(filePath)
	default:
		return ParsedDocument{}, fmt.Errorf("不支持的文件类型: %s", extension)
	}
}

// NormalizeText 用于查重比对的字符串规范化（折叠所有连续空白为单空格）。
func NormalizeText(text string) string {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	text = strings.ReplaceAll(text, "\r", "\n")
	reSpace := regexp.MustCompile(`\s+`)
	text = reSpace.ReplaceAllString(text, " ")
	return strings.TrimSpace(text)
}

// NormalizePageText 保留换行，仅清空白行和行内首尾空白。
func NormalizePageText(text string) string {
	text = strings.ReplaceAll(text, "\u00a0", " ")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	lastBlank := true
	for _, line := range lines {
		line = sanitizeExtractedLine(line)
		if line == "" {
			if !lastBlank && len(out) > 0 {
				out = append(out, "")
			}
			lastBlank = true
			continue
		}
		out = append(out, line)
		lastBlank = false
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func SplitParagraphs(text string) []string {
	text = normalizeParagraphBoundaries(text)
	parts := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(parts))
	for _, item := range parts {
		item = NormalizeText(item)
		if utf8Len(item) < 6 {
			continue
		}
		out = append(out, chunkText(item, maxParagraphRunes)...)
	}
	if len(out) == 0 && NormalizeText(text) != "" {
		return chunkText(NormalizeText(text), maxParagraphRunes)
	}
	return out
}

// NormalizedTextSHA256 对规范化后的文本求哈希，用于「解析后文本相同」快路径。
func NormalizedTextSHA256(text string) string {
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(NormalizeText(text)))
	return hex.EncodeToString(sum[:])
}

// ============================================================================
// PDF 解析
// ============================================================================

func parsePDF(filePath string) (ParsedDocument, error) {
	// 主路径：调用 pdftotext (Poppler) 子进程。
	if parsed, err := parsePDFViaPdftotext(filePath); err == nil && parsed.Text != "" {
		if needsOCR(parsed) {
			return ParsedDocument{}, ErrRequiresOCR
		}
		return parsed, nil
	}
	// 备路径：仓库内本地化的 ledongthuc/pdf 库。
	if parsed, err := parsePDFWithLibrary(filePath); err == nil && parsed.Text != "" {
		if needsOCR(parsed) {
			return ParsedDocument{}, ErrRequiresOCR
		}
		return parsed, nil
	}
	// 兜底：原始字节正则抓取（绝大多数中文 PDF 无效，仅保留兼容）。
	parsed, err := parsePDFFallback(filePath)
	if err != nil {
		return ParsedDocument{}, err
	}
	if needsOCR(parsed) {
		return ParsedDocument{}, ErrRequiresOCR
	}
	return parsed, nil
}

func needsOCR(parsed ParsedDocument) bool {
	if utf8Len(NormalizeText(parsed.Text)) < 20 {
		return true
	}
	if extractedTextLooksGarbled(parsed.PageTexts) {
		return true
	}
	return false
}

func BuildDiagnostics(parsed ParsedDocument) ParseDiagnostics {
	diag := ParseDiagnostics{
		NormalizedChars: utf8Len(NormalizeText(parsed.Text)),
		PageCharCounts:  make([]int, 0, len(parsed.PageTexts)),
	}
	for _, page := range parsed.PageTexts {
		pageChars := utf8Len(NormalizeText(page))
		diag.PageCharCounts = append(diag.PageCharCounts, pageChars)
		if pageChars > 0 {
			diag.NonEmptyPages++
		}
		for _, line := range strings.Split(page, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			diag.TotalLines++
			if isLikelyGarbledLine(line) {
				diag.GarbledLines++
			}
		}
	}
	if diag.TotalLines > 0 {
		diag.GarbledRate = float64(diag.GarbledLines) / float64(diag.TotalLines)
	}
	return diag
}

func sanitizeExtractedLine(line string) string {
	line = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError:
			return -1
		case r == '\t':
			return ' '
		case r < 32 && r != '\n':
			return -1
		default:
			return r
		}
	}, line)
	line = strings.TrimSpace(line)
	line = regexp.MustCompile(`[ ]{2,}`).ReplaceAllString(line, " ")
	if isLikelyGarbledLine(line) {
		return ""
	}
	return line
}

func isLikelyGarbledLine(line string) bool {
	runes := []rune(strings.TrimSpace(line))
	if len(runes) < 6 {
		return false
	}
	validCount := 0
	suspiciousCount := 0
	for _, r := range runes {
		switch {
		case unicode.Is(unicode.Han, r), unicode.IsLetter(r), unicode.IsDigit(r):
			validCount++
		case strings.ContainsRune("，。；：！？、（）()《》“”‘’【】[]-—/,.:%+ ", r):
			validCount++
		case unicode.IsPunct(r):
			validCount++
		case unicode.IsSymbol(r):
			suspiciousCount++
		default:
			suspiciousCount++
		}
	}
	total := len(runes)
	if suspiciousCount == 0 {
		return false
	}
	if validCount == 0 && suspiciousCount*2 >= total {
		return true
	}
	return suspiciousCount*100/total >= 35
}

func extractedTextLooksGarbled(pageTexts []string) bool {
	totalLines := 0
	garbledLines := 0
	for _, page := range pageTexts {
		for _, line := range strings.Split(page, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			totalLines++
			if isLikelyGarbledLine(line) {
				garbledLines++
			}
		}
	}
	if totalLines == 0 {
		return false
	}
	return garbledLines*100/totalLines >= 30
}

// parsePDFViaPdftotext 调用 Poppler 的 pdftotext。
// 期望命令位于 release 同目录的 pdftotext(.exe) 或 PATH 内。
func parsePDFViaPdftotext(filePath string) (ParsedDocument, error) {
	binPath, err := resolvePdftotextBinary()
	if err != nil {
		return ParsedDocument{}, err
	}
	// -enc UTF-8     : 输出 UTF-8
	// -layout        : 保持二维布局（对表格友好；不指定 -raw 也行）
	// -nopgbrk 不能用，需要 \f 作为页分隔
	// -q             : 关闭进度
	// -              : stdout
	cmd := exec.Command(binPath, "-enc", "UTF-8", "-layout", "-q", filePath, "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return ParsedDocument{}, fmt.Errorf("pdftotext 调用失败: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	raw := stdout.String()
	rawPages := strings.Split(raw, "\f")
	pageTexts := make([]string, 0, len(rawPages))
	for _, page := range rawPages {
		normalized := NormalizePageText(page)
		// 即使页面是空也保留一个空字符串，便于页码对齐。
		pageTexts = append(pageTexts, normalized)
	}
	// 删除末尾的空页（pdftotext 常在结尾追加一个空段）
	for len(pageTexts) > 0 && strings.TrimSpace(pageTexts[len(pageTexts)-1]) == "" {
		pageTexts = pageTexts[:len(pageTexts)-1]
	}
	nonEmptyParts := make([]string, 0, len(pageTexts))
	for _, page := range pageTexts {
		if strings.TrimSpace(page) != "" {
			nonEmptyParts = append(nonEmptyParts, page)
		}
	}
	joined := strings.Join(nonEmptyParts, "\n\n")
	if joined == "" {
		return ParsedDocument{}, errors.New("pdftotext 未提取到文本")
	}
	pageCount := len(pageTexts)
	if pageCount == 0 {
		pageCount = 1
	}
	return ParsedDocument{
		Text:      joined,
		PageCount: pageCount,
		PageTexts: pageTexts,
		Engine:    "pdftotext",
	}, nil
}

func parsePDFWithLibrary(filePath string) (ParsedDocument, error) {
	file, reader, err := pdf.Open(filePath)
	if err != nil {
		return ParsedDocument{}, err
	}
	defer file.Close()

	fonts := make(map[string]*pdf.Font)
	pageTexts := make([]string, 0)
	for pageIndex := 1; pageIndex <= reader.NumPage(); pageIndex++ {
		page := reader.Page(pageIndex)
		for _, name := range page.Fonts() {
			if _, ok := fonts[name]; !ok {
				font := page.Font(name)
				fonts[name] = &font
			}
		}
		pageText, err := page.GetPlainText(fonts)
		if err != nil {
			return ParsedDocument{}, err
		}
		pageTexts = append(pageTexts, NormalizePageText(pageText))
	}
	nonEmptyPages := make([]string, 0, len(pageTexts))
	for _, pageText := range pageTexts {
		if strings.TrimSpace(pageText) != "" {
			nonEmptyPages = append(nonEmptyPages, pageText)
		}
	}
	joined := strings.Join(nonEmptyPages, "\n\n")
	if joined == "" {
		return ParsedDocument{}, errors.New("go-pdf 库未提取到文本")
	}
	pageCount := reader.NumPage()
	if pageCount < 1 {
		pageCount = 1
	}
	return ParsedDocument{
		Text:      joined,
		PageCount: pageCount,
		PageTexts: pageTexts,
		Engine:    "go-pdf-ledongthuc-local",
	}, nil
}

// resolvePdftotextBinary 顺序查找 pdftotext：
//  1. 环境变量 PDFTOTEXT_BIN 指定的路径
//  2. 与当前可执行文件同目录下的 bin/pdftotext(.exe) 或 ./pdftotext(.exe)
//  3. PATH 中的 pdftotext
func resolvePdftotextBinary() (string, error) {
	name := "pdftotext"
	if runtime.GOOS == "windows" {
		name = "pdftotext.exe"
	}
	if env := strings.TrimSpace(os.Getenv("PDFTOTEXT_BIN")); env != "" {
		if isExecutable(env) {
			return env, nil
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		for _, sub := range []string{".", "bin", "vendor"} {
			candidate := filepath.Join(exeDir, sub, name)
			if isExecutable(candidate) {
				return candidate, nil
			}
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", fmt.Errorf("未找到 pdftotext 可执行文件")
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	// Windows 上 Stat 已经能判断存在性，权限位作用有限。
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func parsePDFFallback(filePath string) (ParsedDocument, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return ParsedDocument{}, err
	}
	re := regexp.MustCompile(`\(([^()]*)\)`)
	matches := re.FindAllSubmatch(data, -1)
	lines := make([]string, 0, len(matches))
	for _, item := range matches {
		text := decodePDFString(item[1])
		text = NormalizeText(text)
		if utf8Len(text) >= 6 {
			lines = append(lines, text)
		}
	}
	joined := NormalizePageText(strings.Join(lines, "\n"))
	if joined == "" {
		return ParsedDocument{}, errors.New("PDF 兜底未提取到文本")
	}
	return ParsedDocument{
		Text:      joined,
		PageCount: 1,
		PageTexts: []string{joined},
		Engine:    "go-pdf-besteffort",
	}, nil
}

func decodePDFString(raw []byte) string {
	var b bytes.Buffer
	escape := false
	for _, ch := range raw {
		if escape {
			switch ch {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(ch)
			}
			escape = false
			continue
		}
		if ch == '\\' {
			escape = true
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}


// ============================================================================
// DOCX 解析（流式 encoding/xml）
// ============================================================================

// docxPart 描述一个要解析的 docx 内部 XML 部件。
type docxPart struct {
	name string
	// 是否作为正文（影响切页与是否进入 PageTexts）。
	body bool
}

// parseDocx 用 encoding/xml 流式解析 word/document.xml 并合并辅助部件，
// 正确处理 w:p / w:r / w:t / w:tab / w:br / w:instrText 等节点，
// 按 w:lastRenderedPageBreak 或 w:br[type=page] 切页。
func parseDocx(filePath string) (ParsedDocument, error) {
	zr, err := zip.OpenReader(filePath)
	if err != nil {
		return ParsedDocument{}, err
	}
	defer zr.Close()

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}

	bodyText, pageTexts, err := readDocxBody(files["word/document.xml"])
	if err != nil {
		return ParsedDocument{}, err
	}

	// 收集所有辅助部件（页眉/页脚/脚注/尾注/批注）。
	auxiliary := make([]string, 0)
	for _, part := range []docxPart{
		{name: "word/footnotes.xml"},
		{name: "word/endnotes.xml"},
		{name: "word/comments.xml"},
	} {
		f, ok := files[part.name]
		if !ok {
			continue
		}
		text, _, err := readDocxBody(f)
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}
		auxiliary = append(auxiliary, text)
	}
	for name, f := range files {
		base := filepath.Base(name)
		if !strings.HasPrefix(base, "header") && !strings.HasPrefix(base, "footer") {
			continue
		}
		if !strings.HasSuffix(base, ".xml") {
			continue
		}
		text, _, err := readDocxBody(f)
		if err != nil || strings.TrimSpace(text) == "" {
			continue
		}
		auxiliary = append(auxiliary, text)
	}

	bodyText = strings.TrimSpace(bodyText)
	if bodyText == "" && len(auxiliary) == 0 {
		return ParsedDocument{}, errors.New("DOCX 未提取到可用文本")
	}

	combined := bodyText
	if len(auxiliary) > 0 {
		combined = strings.TrimSpace(combined + "\n" + strings.Join(auxiliary, "\n"))
	}

	if len(pageTexts) == 0 {
		pageTexts = []string{NormalizePageText(bodyText)}
	}
	pageCount := len(pageTexts)
	if pageCount < 1 {
		pageCount = 1
	}

	return ParsedDocument{
		Text:      combined,
		PageCount: pageCount,
		PageTexts: pageTexts,
		Engine:    "go-docx-xml",
	}, nil
}

// readDocxBody 流式解析一个 docx 内部 XML 文件，返回正文文本和按页切分的页文本。
// 返回的 pageTexts 只对 document.xml 有意义；辅助部件返回 nil。
func readDocxBody(f *zip.File) (string, []string, error) {
	if f == nil {
		return "", nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	// 不严格校验 namespace，统一按 local name 判断。
	dec.Strict = false
	dec.Entity = xml.HTMLEntity

	var (
		fullBuilder strings.Builder
		pageBuilder strings.Builder
		pages       []string
		paragraph   strings.Builder
		inText      bool
		inInstr     bool
		skipDepth   int // 进入需跳过的子树（脚注引用、域代码等）
	)

	flushParagraph := func() {
		line := strings.TrimSpace(paragraph.String())
		if line != "" {
			fullBuilder.WriteString(line)
			fullBuilder.WriteByte('\n')
			pageBuilder.WriteString(line)
			pageBuilder.WriteByte('\n')
		}
		paragraph.Reset()
	}

	flushPage := func() {
		flushParagraph()
		text := strings.TrimSpace(pageBuilder.String())
		pageBuilder.Reset()
		// 即使为空也跳过，避免引入空白页打乱页码估算
		if text != "" {
			pages = append(pages, NormalizePageText(text))
		}
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			local := t.Name.Local
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			switch local {
			case "t":
				inText = true
			case "instrText":
				// 域代码不计入正文
				inInstr = true
			case "tab":
				paragraph.WriteByte('\t')
			case "br":
				typeAttr := attrValue(t.Attr, "type")
				if typeAttr == "page" {
					flushPage()
				} else {
					paragraph.WriteByte('\n')
				}
			case "lastRenderedPageBreak":
				flushPage()
			case "p":
				// 段落开始，无需特殊处理
			case "tc":
				// 表格单元结束时压一个 tab 便于段落判别（此处对 start 不操作）
			case "cr":
				paragraph.WriteByte('\n')
			case "noBreakHyphen":
				paragraph.WriteByte('-')
			case "softHyphen":
				// 忽略
			case "sym":
				if ch := attrValue(t.Attr, "char"); ch != "" {
					if r, ok := parseHexRune(ch); ok {
						paragraph.WriteRune(r)
					}
				}
			case "drawing", "pict", "object":
				// 跳过整个图形/对象子树（其中可能含无关 Drawing XML 文本）
				skipDepth = 1
			}
		case xml.EndElement:
			local := t.Name.Local
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			switch local {
			case "t":
				inText = false
			case "instrText":
				inInstr = false
			case "p":
				flushParagraph()
			case "tr":
				// 表格行结束 → 段落分割
				flushParagraph()
			case "tc":
				paragraph.WriteByte('\t')
			}
		case xml.CharData:
			if skipDepth > 0 {
				continue
			}
			if inInstr {
				continue
			}
			if inText {
				paragraph.Write(t)
			}
		}
	}
	flushPage()
	return strings.TrimSpace(fullBuilder.String()), pages, nil
}

func attrValue(attrs []xml.Attr, name string) string {
	for _, attr := range attrs {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func parseHexRune(value string) (rune, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if strings.HasPrefix(value, "0x") || strings.HasPrefix(value, "0X") {
		value = value[2:]
	}
	var n int64
	for _, ch := range value {
		var d int64
		switch {
		case ch >= '0' && ch <= '9':
			d = int64(ch - '0')
		case ch >= 'a' && ch <= 'f':
			d = int64(ch-'a') + 10
		case ch >= 'A' && ch <= 'F':
			d = int64(ch-'A') + 10
		default:
			return 0, false
		}
		n = n*16 + d
	}
	if n <= 0 || n > 0x10FFFF {
		return 0, false
	}
	return rune(n), true
}

// ============================================================================
// 公共工具
// ============================================================================

func normalizeParagraphBoundaries(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	reBlank := regexp.MustCompile(`[ \t]*\n[ \t]*\n+`)
	text = reBlank.ReplaceAllString(text, "\n")
	reSentence := regexp.MustCompile(`([。！？；])\s*`)
	text = reSentence.ReplaceAllString(text, "$1\n")
	reSection := regexp.MustCompile(`\s*((第[一二三四五六七八九十百千万0-9]+[章节条])|([一二三四五六七八九十]+、)|([0-9]+[.．、]))`)
	text = reSection.ReplaceAllString(text, "\n$1")
	return text
}

func utf8Len(value string) int {
	return len([]rune(value))
}

func chunkText(value string, size int) []string {
	runes := []rune(value)
	if len(runes) <= size {
		return []string{value}
	}
	out := make([]string, 0, (len(runes)/size)+1)
	for start := 0; start < len(runes); start += size {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if utf8Len(chunk) >= 6 {
			out = append(out, chunk)
		}
	}
	return out
}
