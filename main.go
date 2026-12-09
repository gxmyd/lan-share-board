package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

func main() {
	var (
		configFlag = flag.String("config", "", "配置文件路径（默认：程序同目录或当前目录的 config.json）")
		portFlag   = flag.Int("port", 0, "临时覆盖配置文件中的端口号")
	)
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "局域网共享剪贴板服务 v%s\n\n用法: %s [选项]\n\n选项:\n", version, os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintf(flag.CommandLine.Output(), "\n端口等参数请修改配置文件 config.json（首次运行会自动生成）。\n")
	}
	flag.Parse()

	cfg, err := loadConfig(*configFlag)
	if err != nil {
		fatalf("%v", err)
	}
	if *portFlag != 0 {
		cfg.Port = *portFlag
	}
	if err := cfg.validate(); err != nil {
		fatalf("参数不合法: %v", err)
	}

	indexHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		fatalf("内置页面读取失败: %v", err)
	}
	index := []byte(strings.ReplaceAll(string(indexHTML), "__POLL_MS__", strconv.Itoa(cfg.PollMS)))

	store, err := NewStore(cfg.dataPath())
	if err != nil {
		fatalf("数据目录创建失败（%s）: %v", cfg.dataPath(), err)
	}
	if n := store.CleanupOrphans(); n > 0 {
		fmt.Printf("已清理 %d 个残留文件\n", n)
	}

	handler := &WebServer{cfg: cfg, store: store, index: index}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		// 不设 ReadTimeout/WriteTimeout：大文件上传下载可能持续很久
	}

	ln, err := net.Listen("tcp", cfg.addr())
	if err != nil {
		fatalf("%s", listenErrorMessage(cfg, err))
	}

	printBanner(cfg)

	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatalf("服务异常退出: %v", err)
		}
	}()

	if cfg.OpenBrowser && runtime.GOOS == "windows" {
		openBrowser(buildURL(firstIP(), cfg.Port))
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	fmt.Println("\n正在停止服务…")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close()
	}
	fmt.Println("服务已停止")
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "错误: "+format+"\n", args...)
	os.Exit(1)
}

func listenErrorMessage(cfg Config, err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Only one usage of each socket address"),
		strings.Contains(msg, "address already in use"),
		strings.Contains(msg, "permission denied"):
		return fmt.Sprintf("端口 %d 无法监听（可能已被占用或权限不足）。请修改配置文件 %s 中的 \"port\" 后重试。\n原始错误: %v",
			cfg.Port, cfg.path, err)
	}
	return fmt.Sprintf("监听 %s 失败: %v", cfg.addr(), err)
}

func printBanner(cfg Config) {
	fmt.Printf("ShareServer v%s (Go) 已启动\n", version)
	fmt.Printf("  配置文件 : %s\n", cfg.path)
	fmt.Printf("  数据目录 : %s\n", cfg.dataPath())
	fmt.Printf("  监听地址 : %s\n", cfg.addr())
	fmt.Printf("  大小限制 : 文字 %dMB / 单文件 %dMB\n", cfg.MaxTextMB, cfg.MaxFileMB)

	ips := localIPs()
	if len(ips) == 0 {
		fmt.Printf("其他设备访问地址：\n  http://127.0.0.1:%d/ （仅本机）\n", cfg.Port)
		return
	}
	fmt.Println("其他设备访问地址：")
	for _, ip := range ips {
		fmt.Printf("  %s\n", buildURL(ip, cfg.Port))
	}
}

func buildURL(host string, port int) string {
	if host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%d/", host, port)
}

func firstIP() string {
	if ips := localIPs(); len(ips) > 0 {
		return ips[0]
	}
	return "127.0.0.1"
}

// localIPs 收集本机 IPv4，192.168.* 优先，过滤回环/链路本地/组播地址。
func localIPs() []string {
	seen := map[string]struct{}{}
	add := func(ip string) {
		if ip == "" {
			return
		}
		parsed := net.ParseIP(ip)
		if parsed == nil || parsed.To4() == nil {
			return
		}
		if parsed.IsLoopback() || parsed.IsLinkLocalUnicast() || parsed.IsMulticast() || parsed.IsUnspecified() {
			return
		}
		seen[ip] = struct{}{}
	}

	if ifaces, err := net.Interfaces(); err == nil {
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, err := ifc.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				if ipnet, ok := a.(*net.IPNet); ok {
					add(ipnet.IP.String())
				}
			}
		}
	}
	// 兜底：UDP 连接不实际发包，只用来拿到默认出口网卡地址
	if conn, err := net.Dial("udp4", "8.8.8.8:80"); err == nil {
		if ua, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			add(ua.IP.String())
		}
		conn.Close()
	}

	ips := make([]string, 0, len(seen))
	for ip := range seen {
		ips = append(ips, ip)
	}
	sort.Slice(ips, func(i, j int) bool {
		return ipRank(ips[i]) < ipRank(ips[j]) || (ipRank(ips[i]) == ipRank(ips[j]) && ips[i] < ips[j])
	})
	return ips
}

func ipRank(ip string) int {
	if strings.HasPrefix(ip, "192.168.") {
		return 0
	}
	parsed := net.ParseIP(ip)
	if parsed != nil {
		if parsed.IsPrivate() {
			return 1
		}
		return 2
	}
	return 3
}

// openBrowser 仅在 Windows 上自动打开浏览器，不阻塞主流程。
func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	case "darwin":
		cmd = exec.Command("open", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("自动打开浏览器失败（可手动访问 %s）: %v", u, err)
		return
	}
	_ = cmd.Process.Release()
}
