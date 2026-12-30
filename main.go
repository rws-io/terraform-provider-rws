// Command terraform-provider-rws is the OpenTofu and Terraform provider for RWS.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/rws-io/terraform-provider-rws/internal/provider"
)

// version is set by the build.
var version = "dev"

func main() {
	debug := flag.Bool("debug", false, "run so that a debugger can attach")
	flag.Parse()
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.opentofu.org/rws-io/rws",
		Debug:   *debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
