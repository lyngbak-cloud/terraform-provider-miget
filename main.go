package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/provider"
)

var (
	providerType = "miget"
	version      = "dev"
)

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "set to true to run the provider with support for debuggers")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version, providerType), providerserver.ServeOpts{
		Address: "registry.terraform.io/lyngbak-cloud/" + providerType,
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err.Error())
	}
}
