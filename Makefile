TF_VERSION := 1.9.8
GOOS := $(shell go env GOOS)
GOARCH := $(shell go env GOARCH)

.PHONY: build test testacc testacc-tofu tools docs sweep

build:
	go build -o terraform-provider-miget

test:
	go test ./...

testacc:
	TF_ACC=1 TF_ACC_TERRAFORM_PATH=$(CURDIR)/.tools/terraform go test ./internal/provider/ -run 'TestAcc' -parallel 2 -timeout 180m $(TESTARGS)

testacc-tofu:
	TF_ACC=1 TF_ACC_TERRAFORM_PATH=$(shell which tofu) TF_ACC_PROVIDER_HOST=registry.opentofu.org go test ./internal/provider/ -run 'TestAcc' -parallel 2 -timeout 180m $(TESTARGS)

tools:
	mkdir -p .tools
	curl -fsSL -o .tools/terraform.zip https://releases.hashicorp.com/terraform/$(TF_VERSION)/terraform_$(TF_VERSION)_$(GOOS)_$(GOARCH).zip
	unzip -o -q .tools/terraform.zip -d .tools terraform
	rm -f .tools/terraform.zip
	chmod +x .tools/terraform

docs:
	go tool tfplugindocs generate --provider-name miget

sweep:
	TF_ACC=1 go test ./internal/provider/ -v -sweep=all -timeout 30m
