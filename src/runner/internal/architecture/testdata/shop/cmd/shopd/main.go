// Command shopd serves the shop's web addresses and remote calls.
package main

import (
	"log"
	"net/http"
	"os"

	"example.com/shop/gen/shopv1/shopv1connect"
	"example.com/shop/internal/api"
	"example.com/shop/internal/rpc"
	"example.com/shop/internal/store"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "migrate":
			log.Println("migrating")
			return
		case "version":
			log.Println("1.0.0")
			return
		}
	}
	db := store.Open(os.Getenv("SHOP_DATABASE"))
	mux := http.NewServeMux()
	api.Register(mux, db)
	mux.Handle(shopv1connect.NewOrderServiceHandler(rpc.NewOrderService(db)))
	server := &http.Server{Addr: ":8080", Handler: mux}
	log.Fatal(server.ListenAndServe())
}
