package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"mixue/internal/config"
	"mixue/internal/protocol"
	"mixue/internal/server"
	"mixue/internal/sticker"
)

func main() {
	paths := config.Resolve()
	sess := protocol.NewSession(paths)
	client := protocol.NewClient(paths, sess)

	if len(os.Args) < 2 {
		runServe(paths, client, nil)
		return
	}

	sub := os.Args[1]
	args := os.Args[2:]
	switch sub {
	case "serve", "console":
		runServe(paths, client, args)
	case "convert":
		runConvert(paths, client, args)
	case "upload":
		runUpload(paths, client, args)
	case "send-code":
		runSendCode(client, args)
	case "login":
		runLogin(client, args)
	case "works":
		runWorks(client, args)
	case "-h", "--help", "help":
		printUsage()
	default:
		if strings.HasPrefix(sub, "-") {
			runServe(paths, client, os.Args[1:])
			return
		}
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n\n", sub)
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Println(`蜜雪冰城 · 杯贴 DIY (Go 版)

用法:
  mixue [serve] [--port 8788]                    启动本地 Web 控制台（默认）
  mixue convert <图片> [选项]                     转换为严格 900×1230 1-bit PNG
  mixue upload [--img 路径] [--cleanup]           上传成品并执行 5 层校验
  mixue send-code --phone <手机号>                弹出浏览器过滑块并发送短信验证码
  mixue login --phone <手机号> --code <验证码>     换取 Access-Token（--save 写一次性凭证）
  mixue works [--delete <id>...]                  列出或删除账号上的杯贴作品

可用预设 (--preset):
  atkinson_hd  Atkinson 高清艺术抖动 + 锐化（推荐）
  sketch       智能线稿（Sauvola 自适应局部阈值 + Sobel 边缘增强）
  atkinson240  Atkinson 色阶拉伸（100..240）
  atkinson_raw Atkinson 原生亮度抖动
  fs240        Floyd-Steinberg 误差扩散
  bayer8       8×8 Bayer 有序网点
  threshold    硬阈值 128
  threshold150 硬阈值 150`)
}

func runServe(paths config.Paths, client *protocol.Client, args []string) {
	defaultPort := 8788
	if env := strings.TrimSpace(os.Getenv("MIXUE_CONSOLE_PORT")); env != "" {
		if p, err := strconv.Atoi(env); err == nil && p > 0 {
			defaultPort = p
		}
	}
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	port := fs.Int("port", defaultPort, "监听端口 (127.0.0.1)")
	_ = fs.Parse(args)

	if client.Session.ConsumeOneTimeCreds() {
		fmt.Println("已加载一次性凭证文件至内存（原文件已自动删除）")
	}
	tok, _ := client.Session.Creds()
	if tok == "" {
		fmt.Println("提示：当前未配置凭证，可直接在 Web 控制台的「蜜雪账号」卡片内扫码/短信登录。")
	}

	srv := server.New(paths, client, *port)
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintf(os.Stderr, "启动失败: %v\n", err)
		os.Exit(1)
	}
}

func runConvert(paths config.Paths, client *protocol.Client, args []string) {
	fs := flag.NewFlagSet("convert", flag.ExitOnError)
	outPath := fs.String("out", paths.StrictImg, "输出 PNG 路径")
	preset := fs.String("preset", "atkinson_hd", "转换预设")
	fit := fs.String("fit", "contain", "适配方式: contain | cover | stretch")
	noTrim := fs.Bool("no-trim", false, "不自动裁切白边")
	invert := fs.Bool("invert", false, "反色")
	doUpload := fs.Bool("upload", false, "转换完成后直接上传")
	_ = fs.Parse(args)

	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "用法: mixue convert <输入图片> [--preset atkinson_hd|sketch|...]")
		os.Exit(2)
	}
	inPath := fs.Arg(0)
	raw, err := os.ReadFile(inPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取输入图片失败: %v\n", err)
		os.Exit(1)
	}
	img, _, err := sticker.DecodeImage(raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "解码图片失败: %v\n", err)
		os.Exit(1)
	}

	opts, ok := sticker.Presets[*preset]
	if !ok {
		fmt.Fprintf(os.Stderr, "未知预设: %s（可用: %s）\n", *preset, strings.Join(sticker.PresetNames(), ", "))
		os.Exit(2)
	}
	opts.Fit = *fit
	opts.Trim = !*noTrim
	opts.Invert = *invert

	pngBytes, err := sticker.ToStrictBytes(img, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "转换失败: %v\n", err)
		os.Exit(1)
	}
	_ = paths.EnsureWorkDirs()
	if err := os.WriteFile(*outPath, pngBytes, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "写入失败: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("生成: %s  %d bytes  sha256=%s\n", *outPath, len(pngBytes), protocol.SHA256Hex(pngBytes))
	fmtOK, notes := sticker.CheckFormat(pngBytes)
	for _, n := range notes {
		fmt.Println(" ", n)
	}
	if !fmtOK {
		os.Exit(1)
	}

	if *doUpload {
		fmt.Println("=== 开始上传 ===")
		res := client.UploadAndVerify(context.Background(), pngBytes, protocol.UploadOptions{
			Save:         true,
			SaveEvidence: true,
		}, func(s string) { fmt.Println(s) })
		if !res.Success {
			os.Exit(1)
		}
	}
}

func runUpload(paths config.Paths, client *protocol.Client, args []string) {
	fs := flag.NewFlagSet("upload", flag.ExitOnError)
	imgPath := fs.String("img", envOr("MIXUE_IMG", paths.StrictImg), "待上传 PNG 路径")
	cleanup := fs.Bool("cleanup", os.Getenv("MIXUE_CLEANUP") == "1", "验完后自动删除作品")
	dryRun := fs.Bool("dry-run", os.Getenv("MIXUE_DRYRUN") == "1", "仅获取预签名，不上传")
	putOnly := fs.Bool("put-only", os.Getenv("MIXUE_PUT_ONLY") == "1", "仅 PUT 并回读，不调用 work/save")
	_ = fs.Parse(args)

	raw, err := os.ReadFile(*imgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取图片失败: %v\n", err)
		os.Exit(1)
	}
	res := client.UploadAndVerify(context.Background(), raw, protocol.UploadOptions{
		Save:         !*putOnly,
		Cleanup:      *cleanup,
		DryRun:       *dryRun,
		SaveEvidence: true,
	}, func(s string) { fmt.Println(s) })
	if !res.Success {
		os.Exit(1)
	}
}

func runSendCode(client *protocol.Client, args []string) {
	fs := flag.NewFlagSet("send-code", flag.ExitOnError)
	phone := fs.String("phone", os.Getenv("MIXUE_PHONE"), "11 位手机号")
	timeoutSec := fs.Int("timeout", 300, "等待滑块超时秒数")
	_ = fs.Parse(args)

	if strings.TrimSpace(*phone) == "" {
		fmt.Fprintln(os.Stderr, "需要手机号: --phone 或环境变量 MIXUE_PHONE")
		os.Exit(2)
	}
	res, err := client.SendSMSWithBrowserCaptcha(
		context.Background(),
		strings.TrimSpace(*phone),
		time.Duration(*timeoutSec)*time.Second,
		func(s string) { fmt.Println(s) },
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "发码失败: %v\n", err)
		os.Exit(1)
	}
	if res.Verdict != "sent" {
		os.Exit(1)
	}
}

func runLogin(client *protocol.Client, args []string) {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	phone := fs.String("phone", os.Getenv("MIXUE_PHONE"), "11 位手机号")
	code := fs.String("code", os.Getenv("MIXUE_CODE"), "6 位短信验证码")
	save := fs.Bool("save", false, "写入一次性凭证文件 work/secrets/mixue_creds.json")
	verify := fs.Bool("verify", false, "登录后查询作品列表验证")
	_ = fs.Parse(args)

	if strings.TrimSpace(*phone) == "" || strings.TrimSpace(*code) == "" {
		fmt.Fprintln(os.Stderr, "需要 --phone 和 --code（或环境变量 MIXUE_PHONE / MIXUE_CODE）")
		os.Exit(2)
	}
	res, err := client.LoginWithSMS(context.Background(), strings.TrimSpace(*phone), strings.TrimSpace(*code), os.Getenv("MIXUE_CID"), os.Getenv("MIXUE_APPID"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "登录失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("登录成功 ✔")
	fmt.Println("  Access-Token :", protocol.MaskSecret(res.Token))
	fmt.Println("  x-ssos-cid   :", protocol.MaskSecret(res.CID))
	client.Session.Set(res.Token, res.CID)

	if *save {
		if err := client.Session.SaveOneTimeCreds(res.Token, res.CID); err != nil {
			fmt.Fprintf(os.Stderr, "保存一次性凭证失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("  已写入一次性凭证文件（控制台或下次上传读完即删）")
	}
	if *verify {
		works, err := client.ListWorks(context.Background())
		if err != nil {
			fmt.Fprintf(os.Stderr, "验证失败: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("  当前账号作品数: %d\n", len(works))
		for _, w := range works {
			fmt.Printf("   - %s  %s\n", w.ID, w.ImageURL)
		}
	}
}

func runWorks(client *protocol.Client, args []string) {
	fs := flag.NewFlagSet("works", flag.ExitOnError)
	_ = fs.Parse(args)
	delIDs := fs.Args()

	works, err := client.ListWorks(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "读取作品列表失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("当前作品数: %d\n", len(works))
	for _, w := range works {
		fmt.Printf("  - %s  %s\n", w.ID, w.ImageURL)
	}
	if len(delIDs) == 0 {
		return
	}
	failed := false
	for _, id := range delIDs {
		ok, resp, err := client.DeleteWork(context.Background(), id)
		if err != nil || !ok {
			fmt.Printf("delete id=%s FAIL (%v %v)\n", id, err, resp)
			failed = true
		} else {
			fmt.Printf("delete id=%s PASS\n", id)
		}
	}
	if failed {
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
