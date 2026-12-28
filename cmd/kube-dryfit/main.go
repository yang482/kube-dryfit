// Command kube-dryfit은 배포 전에 앱의 준비 시간을 잰다.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yang482/kube-dryfit/internal/cli"
	"github.com/yang482/kube-dryfit/internal/docker"
)

func main() {
	os.Exit(run())
}

func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cli.Run(ctx, os.Args[1:], docker.New(), os.Stdout, os.Stderr)
}
