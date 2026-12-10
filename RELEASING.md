# Releasing

Pushing a `v*` tag runs `.github/workflows/release.yml`. GoReleaser builds the zips, writes `SHA256SUMS`, signs it with GPG and creates the GitHub release. The Terraform Registry picks the release up through a webhook.

Status key: **[checked]** confirmed while writing the pipeline, **[unverified]** written from documentation or memory and not run.

## One-time setup (owner)

### 1. Create a signing key locally

The Registry accepts RSA or DSA keys; it does not accept ECC keys. **[unverified]**

```sh
gpg --full-generate-key        # choose RSA, 4096 bits, set a passphrase
gpg --list-secret-keys --keyid-format=long
gpg --armor --export-secret-keys <KEY_ID>   # value for GPG_PRIVATE_KEY
gpg --armor --export <KEY_ID>               # public key for the Registry
```

Keep the private key and passphrase out of the repo and out of chat.

### 2. Add repo secrets

In GitHub: repo Settings > Secrets and variables > Actions. Names only:

- `GPG_PRIVATE_KEY`: the armored private key
- `PASSPHRASE`: its passphrase

`GITHUB_TOKEN` is provided by Actions; no setup. **[checked]** The workflow reads these names.

### 3. Register the provider and add the public key

1. Sign in at https://registry.terraform.io with a GitHub account that is an owner of the `TidyDaily` org. **[unverified]**
2. Add the public key under the namespace's signing keys (User Settings > Signing Keys, choosing the `tidydaily` namespace). **[unverified]**
3. Publish > Provider, pick `TidyDaily/terraform-provider-phoenixalerts`. The repo must be public and named `terraform-provider-<NAME>`. **[unverified]**

The source address is `tidydaily/phoenixalerts`, matching `main.go`. **[checked]**

## Cutting a release

From an up-to-date `main`:

```sh
make generate && git diff --exit-code   # docs/ must be current
git tag v0.1.0
git push origin v0.1.0
```

Then watch the Release workflow. A release needs the zips, `SHA256SUMS`, `SHA256SUMS.sig` and the manifest attached, and must not be a draft. **[unverified]** against the Registry.

## Checking the config without secrets

```sh
go run github.com/goreleaser/goreleaser/v2@latest check
go run github.com/goreleaser/goreleaser/v2@latest release --snapshot --clean --skip=sign,publish
```

**[checked]** Both pass locally. Signing and the Registry ingest have not been run.

## Notes

- Fix a bad release with a new patch tag, not a re-tag. **[unverified]** Registry behavior.
- Protocol 6 is declared in `terraform-registry-manifest.json` and served by `providerserver` in `main.go`. **[checked]**
