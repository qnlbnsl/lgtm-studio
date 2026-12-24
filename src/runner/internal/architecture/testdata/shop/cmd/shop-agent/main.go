// Command shop-agent runs on a warehouse machine and takes the server's calls.
package main

import (
	"context"
	"log"
	"os"

	"example.com/shop/internal/agent"
)

func main() {
	worker := agent.New()
	reporter := agent.NewReporter(os.Getenv("SHOP_SERVER"))
	_ = reporter.Restock(context.Background())
	if err := worker.Run(context.Background()); err != nil {
		log.Fatal(err)
	}
}
