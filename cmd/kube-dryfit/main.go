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
	// 등록하지 않으면 출력 파이프가 닫혔을 때 정리하지 못하고 종료된다. 등록하면 쓰기 오류로 처리할 수 있다.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return cli.Run(ctx, os.Args[1:], docker.New(), os.Stdout, os.Stderr)
}
