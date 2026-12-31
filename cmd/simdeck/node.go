package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"simdeck/internal/core"
)

func node(ctx context.Context, args []string, out io.Writer) error {
	var o core.NodeOptions
	f := flag.NewFlagSet("simdeck node", flag.ContinueOnError)
	f.SetOutput(out)
	f.BoolVar(&o.List, "list", false, "列出已就绪设备 ID，不启动节点")
	f.BoolVar(&o.Group, "group", false, "为所选设备生成一把共享密钥；默认每台设备独立")
	f.IntVar(&o.Port, "port", 0, "仅监听 127.0.0.1，0 自动选择")
	f.IntVar(&o.Minutes, "minutes", 5, "只读授权分钟数：1、5、15")
	f.Func("device", "完整设备 ID，可重复指定", func(id string) error { o.Devices = append(o.Devices, id); return nil })
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("请使用 simdeck node --help 查看选项")
	}
	return core.RunNode(ctx, o, out)
}
