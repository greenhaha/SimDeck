package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"simdeck/internal/config"
	"simdeck/internal/core"
)

func node(ctx context.Context, args []string, out io.Writer) error {
	var o core.NodeOptions
	f := flag.NewFlagSet("simdeck node", flag.ContinueOnError)
	f.SetOutput(out)
	f.BoolVar(&o.List, "list", false, config.CLIText("列出已就绪设备 ID，不启动节点", "List ready device IDs without starting a node"))
	f.BoolVar(&o.Group, "group", false, config.CLIText("为所选设备生成一把共享密钥；默认每台设备独立", "Share one key across selected devices (default: one per device)"))
	f.IntVar(&o.Port, "port", 0, config.CLIText("仅监听 127.0.0.1，0 自动选择", "Listen only on 127.0.0.1 (0 selects an available port)"))
	f.IntVar(&o.Minutes, "minutes", 5, config.CLIText("只读授权分钟数：1、5、15", "Read-only access in minutes: 1, 5 or 15"))
	f.Func("device", config.CLIText("完整设备 ID，可重复指定", "Full device ID; can be repeated"), func(id string) error { o.Devices = append(o.Devices, id); return nil })
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New(config.CLIText("请使用 simdeck node --help 查看选项", "Run simdeck node --help for options"))
	}
	return core.RunNode(ctx, o, out)
}
