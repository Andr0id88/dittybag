## What and why

<!-- A short description of the change and the reason for it. -->

## Checklist

- [ ] `go test -race ./...` passes
- [ ] `go vet ./...` and `golangci-lint run` are clean
- [ ] `go generate ./...` leaves no diff
- [ ] README updated if behaviour changed
- [ ] Safety rules kept: no sudo, read-only cluster access, sync never removes, confirm before removal, checksum before use
