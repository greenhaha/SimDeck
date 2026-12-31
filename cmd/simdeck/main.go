// Command simdeck serves Studio directly. It never starts the desktop app.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"

	"simdeck/internal/core"
)

const usage = `SimDeck Studio · 独立浏览器工作台
  simdeck studio [--port 0] [--no-open]
  simdeck node --list
  simdeck node --device ID [--device ID ...] [--port 0] [--minutes 5] [--group]
  simdeck --version

仅监听 127.0.0.1，默认使用随机端口。无需安装 SimDeck 桌面版。
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	switch args[0] {
	case "--version", "version", "-v":
		fmt.Fprintln(out, "SimDeck", core.Version)
		return nil
	case "--help", "help", "-h":
		fmt.Fprint(out, usage)
		return nil
	case "node":
		return node(ctx, args[1:], out)
	case "studio":
	default:
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("simdeck studio", flag.ContinueOnError)
	flags.SetOutput(out)
	port := flags.Int("port", 0, "本机端口，0 表示自动选择")
	manual := flags.Bool("no-open", false, "仅向当前终端输出一次性启动链接，不打开浏览器")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("请使用 simdeck studio [--port 0..65535] [--no-open]")
	}
	renew := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(in)
		for scanner.Scan() {
			if scanner.Text() != "" {
				continue
			}
			select {
			case renew <- struct{}{}:
			case <-ctx.Done():
				return
			}
		}
	}()
	fmt.Fprintln(out, "SimDeck Studio", core.Version, "· 本机模式")
	return core.RunStudio(ctx, *port, renew, func(link string) {
		fmt.Fprintln(out, "保持此终端运行。回车重新打开，Ctrl+C 停止。新登录将替换原管理会话。")
		if *manual || openBrowser(link) != nil {
			fmt.Fprintln(out, "请在本机浏览器打开以下一次性管理链接（2 分钟内有效，请勿分享或记录）：")
			fmt.Fprintln(out, link)
		} else {
			fmt.Fprintln(out, "已请求打开系统浏览器。如未显示，请使用 --no-open 手动打开。")
		}
	})
}

func openBrowser(link string) error {
	if runtime.GOOS == "windows" {
		c := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", link)
		if err := c.Start(); err != nil {
			return err
		}
		return c.Process.Release()
	}
	return exec.Command("/usr/bin/open", link).Run()
}
