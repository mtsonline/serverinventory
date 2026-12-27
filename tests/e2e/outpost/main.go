// Command outpost runs an outpost for the browser tests, without installing anything:
// outpost URL CODE NETWORKS PORTS
package main

import (
	"context"
	"log"
	"os"

	"github.com/mtsonline/serverinventory/internal/helper"
)

func main() {
	networks, ports, err := helper.Ranges(os.Args[3], os.Args[4])
	if err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "si-outpost-")
	if err != nil {
		log.Fatal(err)
	}
	client, err := helper.NewClient("")
	if err != nil {
		log.Fatal(err)
	}
	o := &helper.Outpost{OutpostState: helper.OutpostState{Server: os.Args[1], Networks: networks, Ports: ports}, Dir: dir, Version: "e2e", Client: client}
	name, err := o.Join(context.Background(), os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	log.Println("outpost", name)
	err = o.Run(context.Background())
	_ = os.RemoveAll(dir)
	log.Fatal(err)
}
