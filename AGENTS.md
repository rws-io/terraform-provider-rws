# terraform-provider-rws

The OpenTofu provider for RWS. README.md says how it is built, installed and tested; docs/ is what users read.

- **It speaks to the RWS API alone** (`/api/v1` of the console), never to ctm. The contract is in the item rws-siy7 of
  RWS's document store. `internal/fakeapi` answers it for tests: change it only when the contract changes.
- **`internal/client`** is the API: retries, turns, the endpoint's rules. **`internal/provider`** is what OpenTofu sees.
- **The secret key** is in no log, error or state. Never log a header or a body. Redirects are not followed.
- **A VM is gone only when the API says `not_found`.** Any other 404 is an error: forgetting a VM makes a second one.
- **Replacing a VM loses its data.** A way to write the same thing differently must never do it.
- **Who logs in** (`ssh_public_key`, `tenant_keys`) is fixed as a VM is made. Left out, or not known (a state of 0.1.0,
  an API that does not say), it never replaces a VM; `wayIn` refuses a new one without either.
- **A second plan is always empty.** `sameSettings` in `vm_resource.go` keeps it so. A new attribute goes in there too.
- **An interrupted create is a warning**, so that the VM is not marked to be made anew.
- **RWS makes a VM known only a while after it accepts it.** The change's id stays in the private state until its end is
  seen (`settle`). A create that ends in `taken` met another's VM: it is never kept in the state, nor removed.
- A new attribute needs its line in docs/; a test compares them. docs/ is written by hand.
- Before a commit: `gofmt -l .`, `go vet ./...`, staticcheck, `TF_ACC=1 go test ./...`.
- A release: `VERSION`, `CHANGELOG.md`. Pushing, tagging and publishing are the person's.
