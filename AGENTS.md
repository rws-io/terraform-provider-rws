# terraform-provider-rws

The OpenTofu provider for RWS. README.md says how it is built, installed and tested; docs/ is what users read.

- **It speaks to the RWS API alone** (`/api/v1` of the console), never to ctm. The contract is in the item rws-siy7 of
  RWS's document store, and in the console's docs/api.md, docs/buckets.md, docs/images.md and docs/dns.md. `internal/fakeapi` answers it for tests:
  change it only when the contract changes.
- **`internal/client`** is the API: retries, turns, the endpoint's rules. **`internal/provider`** is what OpenTofu sees.
- **The secret key** is in no log, error or state. Never log a header or a body. Redirects are not followed.
- **A thing is gone only when the API says `not_found`.** Any other 404 is an error: forgetting a VM makes a second one.
- **Replacing a VM loses its data.** A way to write the same thing differently must never do it.
- **Who logs in** (`ssh_public_key`, `tenant_keys`) is fixed as a VM is made. Left out, or not known (a state of 0.1.0,
  an API that does not say), it never replaces a VM; `wayIn` refuses a new one without either.
- **A second plan is always empty.** `sameSettings` in `vm_resource.go` keeps it so. A new attribute goes in there too.
- **A plan does not refuse what only an apply must not do**: before a destroy OpenTofu plans too, and an error stops it.
  It warns, and the apply refuses. Only what would destroy a VM and then fail to make it is an error in a plan.
- **Which VM has an address is said at the VM**, with no resource for the association, so that a VM made anew has it
  again in the same apply.
- **An `unconfirmed` change is done and kept**: a warning, never an error, which would have the thing made anew.
- **For a bucket `unconfirmed` is not "done"**: whether it is, is read at the bucket.
- **A bucket key's `POST` is never just repeated**: a lost answer has left a key whose secret nobody has. It is removed, and
  another made; one that was there before is never touched (`CreateBucketKey`).
- **An image is never saved to mend another save**: it shuts a VM down. Whatever became of one that was accepted, it is kept in
  the state with a warning (`making.keeps`); only one that failed and is not there is an error. The first `vm` written for an
  imported image is believed.
- **The site may keep images although `features` does not say so** (a tenant without VMs): a plan warns only when the VM is
  there, and the API has the last word. **DNS that is down is said as no DNS**, or in a code of its own: show its words, and
  never read either as "gone".
- **DNS is compared as RWS writes it** (`dns_text.go`), and kept as the files write it.
- **Two of the tenant's own images are two**, also when their names differ in a date only (`ownImage`).
- **An interrupted create is a warning**, so that the VM is not marked to be made anew.
- **RWS makes a VM known only a while after it accepts it.** The change's id stays in the private state until its end is
  seen (`settle`). A create that ends in `taken` met another's VM: it is never kept in the state, nor removed.
- A new attribute needs its line in docs/; a test compares them. docs/ is written by hand.
- Before a commit: `gofmt -l .`, `go vet ./...`, staticcheck, `TF_ACC=1 go test ./...`.

## A release

- **vrm releases it** (anfs's release manager; the resource is `releases/terraform-provider-rws` in rws/extensions): it
  sets `VERSION`, tags and pushes, and waits for the checksums. Nobody pushes a tag by hand; a release is the person's go.
- **Before the cut**, `CHANGELOG.md` has the version's section (`## X.Y.Z`), for the people who use the provider. It is
  the GitHub release's text (`scripts/release-notes`). vrm's own notes stay in RWS's document store.
- **The tag's workflow** (`release.yml`) refuses a tag that is not `VERSION`'s or has no section, runs `test.yml`, then
  goreleaser (`.goreleaser.yml`). The registries read the names of the files: change none.
- **Try the build here**, publishing nothing, then test what it made:

      GORELEASER_CURRENT_TAG=v$(cat VERSION) mise exec goreleaser@2.20.7 -- goreleaser release --snapshot --clean
      scripts/release-mirror dist /tmp/rws-mirror
      TF_ACC=1 RWS_TEST_MIRROR=/tmp/rws-mirror go test ./internal/acceptance

- **Signing is off.** OpenTofu's registry does not ask for a key, but `tofu init` fails without a `SHA256SUMS.sig`, so
  `scripts/sign` writes one that says there is none. The secrets `GPG_PRIVATE_KEY` (RSA) and `GPG_PASSPHRASE` turn
  signing on. Give the registry the public key only after a signed release: from then on OpenTofu refuses every version
  that is not signed with it. Terraform's registry takes signed releases only.
