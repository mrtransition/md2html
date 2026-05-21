package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed templates/*.html
var templatesFS embed.FS

type PageData struct {
	Title        string
	MarkdownJSON template.JS
}

var (
	inputFile    string
	outputFile   string
	templateFile string
	styleName    string
	showVersion  bool

	batchMode   bool
	rootDir     string
	excludeDirs string
	dryRun      bool
	force       bool
)

func main() {
	flag.StringVar(&inputFile, "i", "", "输入 Markdown 文件路径 (使用 '-' 表示从标准输入读取)")
	flag.StringVar(&inputFile, "input", "", "输入 Markdown 文件路径")
	flag.StringVar(&outputFile, "o", "", "输出 HTML 文件路径")
	flag.StringVar(&outputFile, "output", "", "输出 HTML 文件路径")
	flag.StringVar(&templateFile, "t", "", "自定义模板：可以是文件路径或目录路径")
	flag.StringVar(&templateFile, "template", "", "自定义模板：文件或目录")
	flag.StringVar(&styleName, "s", "purewhite", "预置风格: github, wechat, minimal, technical, interactive, purewhite, darkgeek, business, freshart, cyberfuture, cute")
	flag.StringVar(&styleName, "style", "purewhite", "预置风格")
	flag.BoolVar(&showVersion, "v", false, "显示版本信息")
	flag.BoolVar(&showVersion, "version", false, "显示版本信息")

	flag.BoolVar(&batchMode, "b", false, "批量转换模式")
	flag.BoolVar(&batchMode, "batch", false, "批量转换模式")
	flag.StringVar(&rootDir, "root", ".", "批量模式下扫描根目录")
	flag.StringVar(&excludeDirs, "exclude", "", "排除的目录/文件，逗号分隔")
	flag.BoolVar(&dryRun, "dry-run", false, "仅预览不生成")
	flag.BoolVar(&force, "force", false, "强制覆盖已存在的 HTML 文件")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "用法: %s [选项] (-i <文件> | -b)\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\n批量转换示例:\n  %s -b --root ./docs -s darkgeek\n", os.Args[0])
	}
	flag.Parse()

	if showVersion {
		fmt.Println("md2html v4.0.0 (embed templates)")
		return
	}

	if batchMode && inputFile != "" {
		fmt.Fprintln(os.Stderr, "错误: 批量模式 (-b) 和单文件模式 (-i) 不能同时使用")
		os.Exit(1)
	}

	if batchMode {
		runBatchConvert()
	} else {
		if inputFile == "" {
			fmt.Fprintln(os.Stderr, "错误: 必须指定输入文件 (-i) 或启用批量模式 (-b)")
			flag.Usage()
			os.Exit(1)
		}
		runSingleFile()
	}
}

// runSingleFile 单文件转换
func runSingleFile() {
	var mdContent []byte
	var err error
	if inputFile == "-" {
		mdContent, err = io.ReadAll(os.Stdin)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取标准输入失败: %v\n", err)
			os.Exit(1)
		}
	} else {
		mdContent, err = os.ReadFile(inputFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取输入文件失败: %v\n", err)
			os.Exit(1)
		}
	}

	if outputFile == "" && inputFile != "-" {
		ext := filepath.Ext(inputFile)
		outputFile = strings.TrimSuffix(inputFile, ext) + ".html"
	}

	title := extractTitle(mdContent, inputFile)
	jsonMarkdown, _ := json.Marshal(string(mdContent))
	data := PageData{
		Title:        title,
		MarkdownJSON: template.JS(jsonMarkdown),
	}

	tmpl, err := loadTemplate(templateFile, styleName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载模板失败: %v\n", err)
		os.Exit(1)
	}

	var finalHTML bytes.Buffer
	if err := tmpl.Execute(&finalHTML, data); err != nil {
		fmt.Fprintf(os.Stderr, "渲染模板失败: %v\n", err)
		os.Exit(1)
	}

	if outputFile == "" {
		_, err = io.Copy(os.Stdout, &finalHTML)
	} else {
		outDir := filepath.Dir(outputFile)
		_ = os.MkdirAll(outDir, 0755)
		err = os.WriteFile(outputFile, finalHTML.Bytes(), 0644)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "写入输出失败: %v\n", err)
		os.Exit(1)
	}
	if outputFile != "" {
		fmt.Printf("✅ 转换成功: %s -> %s (风格: %s)\n", inputFile, outputFile, styleName)
	}
}

// runBatchConvert 批量转换（略作调整，使用相同的 loadTemplate）
func runBatchConvert() {
	excludeMap := make(map[string]bool)
	if excludeDirs != "" {
		for _, item := range strings.Split(excludeDirs, ",") {
			excludeMap[strings.TrimSpace(item)] = true
		}
	}

	var mdFiles []string
	err := filepath.Walk(rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			name := info.Name()
			if excludeMap[name] || (strings.HasPrefix(name, ".") && name != ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(info.Name()), ".md") {
			relPath, _ := filepath.Rel(rootDir, path)
			parts := strings.Split(relPath, string(filepath.Separator))
			for _, part := range parts {
				if excludeMap[part] {
					return nil
				}
			}
			mdFiles = append(mdFiles, path)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "遍历目录失败: %v\n", err)
		os.Exit(1)
	}

	if len(mdFiles) == 0 {
		fmt.Println("未找到任何 .md 文件")
		return
	}

	fmt.Printf("📁 找到 %d 个 Markdown 文件\n", len(mdFiles))
	if dryRun {
		fmt.Println("\n--- 预览模式 ---")
		for _, f := range mdFiles {
			rel, _ := filepath.Rel(rootDir, f)
			outPath := strings.TrimSuffix(f, filepath.Ext(f)) + ".html"
			fmt.Printf("  %s -> %s\n", rel, outPath)
		}
		return
	}

	tmpl, err := loadTemplate(templateFile, styleName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "加载模板失败: %v\n", err)
		os.Exit(1)
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, 10)
	success, skip, fail := 0, 0, 0
	var mu sync.Mutex
	start := time.Now()

	for _, mdPath := range mdFiles {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			outPath := strings.TrimSuffix(path, filepath.Ext(path)) + ".html"
			if !force {
				if _, err := os.Stat(outPath); err == nil {
					mu.Lock()
					skip++
					mu.Unlock()
					fmt.Printf("⏭️  跳过: %s\n", getRelativePath(rootDir, path))
					return
				}
			}

			mdContent, err := os.ReadFile(path)
			if err != nil {
				mu.Lock()
				fail++
				mu.Unlock()
				fmt.Printf("❌ 读取失败: %s\n", getRelativePath(rootDir, path))
				return
			}

			title := extractTitle(mdContent, path)
			jsonMarkdown, _ := json.Marshal(string(mdContent))
			data := PageData{
				Title:        title,
				MarkdownJSON: template.JS(jsonMarkdown),
			}

			var buf bytes.Buffer
			if err := tmpl.Execute(&buf, data); err != nil {
				mu.Lock()
				fail++
				mu.Unlock()
				fmt.Printf("❌ 渲染失败: %s\n", getRelativePath(rootDir, path))
				return
			}

			outDir := filepath.Dir(outPath)
			_ = os.MkdirAll(outDir, 0755)
			if err := os.WriteFile(outPath, buf.Bytes(), 0644); err != nil {
				mu.Lock()
				fail++
				mu.Unlock()
				fmt.Printf("❌ 写入失败: %s\n", getRelativePath(rootDir, path))
				return
			}

			mu.Lock()
			success++
			mu.Unlock()
			fmt.Printf("✅ 成功: %s\n", getRelativePath(rootDir, path))
		}(mdPath)
	}
	wg.Wait()

	fmt.Printf("\n🎉 批量转换完成！ 成功: %d, 跳过: %d, 失败: %d, 耗时: %v\n",
		success, skip, fail, time.Since(start))
}

// loadTemplate 加载模板：优先使用外部模板（文件或目录），否则使用嵌入模板
func loadTemplate(templatePath, style string) (*template.Template, error) {
	// 如果指定了外部模板
	if templatePath != "" {
		info, err := os.Stat(templatePath)
		if err == nil {
			if info.IsDir() {
				// 目录模式：读取目录下的 <style>.html
				file := filepath.Join(templatePath, strings.ToLower(style)+".html")
				content, err := os.ReadFile(file)
				if err == nil {
					return template.New("custom").Parse(string(content))
				}
				// 如果目录下没有对应风格文件，回退到嵌入模板
				fmt.Fprintf(os.Stderr, "警告: 目录 %s 中没有 %s.html，使用内置模板\n", templatePath, style)
			} else {
				// 文件模式：直接使用该文件
				content, err := os.ReadFile(templatePath)
				if err != nil {
					return nil, fmt.Errorf("读取自定义模板文件失败: %v", err)
				}
				return template.New("custom").Parse(string(content))
			}
		} else if !os.IsNotExist(err) {
			// 文件存在但无法访问
			return nil, fmt.Errorf("访问自定义模板路径失败: %v", err)
		}
		// 如果指定的路径不存在，也回退到内置（但给出警告）
		fmt.Fprintf(os.Stderr, "警告: 自定义模板路径 %s 不存在，使用内置模板\n", templatePath)
	}

	// 使用内置嵌入模板
	return loadBuiltinStyle(style)
}

// loadBuiltinStyle 从嵌入的 templatesFS 中读取对应风格模板
func loadBuiltinStyle(style string) (*template.Template, error) {
	filename := fmt.Sprintf("templates/%s.html", strings.ToLower(style))
	content, err := templatesFS.ReadFile(filename)
	if err != nil {
		// 列出可用的风格供参考
		entries, _ := templatesFS.ReadDir("templates")
		var available []string
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, ".html") {
				available = append(available, strings.TrimSuffix(name, ".html"))
			}
		}
		return nil, fmt.Errorf("未知风格: %s，可用风格: %v", style, available)
	}
	return template.New(style).Parse(string(content))
}

// extractTitle 保持不变
func extractTitle(md []byte, sourceName string) string {
	lines := bytes.Split(md, []byte("\n"))
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("# ")) {
			title := bytes.TrimPrefix(trimmed, []byte("# "))
			title = bytes.TrimSpace(title)
			title = bytes.TrimSuffix(title, []byte("#"))
			return string(bytes.TrimSpace(title))
		}
	}
	base := filepath.Base(sourceName)
	if base == "-" {
		return "Markdown 文档"
	}
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if name == "" {
		return "Markdown 文档"
	}
	return name
}

func getRelativePath(root, absPath string) string {
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		return absPath
	}
	return rel
}
