// Command devops runs one Kubernetes workload per process. Only the chosen
// role's credentials and database grants are needed.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"devops/internal/service"
)

const usage = "usage: devops server | devops worker [bind|pending|claim|progress|finish]"

func main() {
	service.Main(func(ctx context.Context) error {
		return run(ctx, os.Args[1:])
	})
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "server":
			return runServer(ctx)
		case "worker":
			return runWorker(ctx)
		case "-h", "--help":
			fmt.Println(usage)
			return nil
		}
	}
	if len(args) == 2 && args[0] == "worker" {
		switch args[1] {
		case "bind", "pending", "claim", "progress", "finish":
			return command(ctx, args[1])
		}
	}
	return errors.New(usage)
}
