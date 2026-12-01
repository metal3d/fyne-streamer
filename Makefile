test:
	go test -cover -coverprofile=coverprofile -v ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

.ONE_SHELL:
citest:
	jackd -r -d dummy &>/dev/null &
	sleep 1
	$(MAKE) test
