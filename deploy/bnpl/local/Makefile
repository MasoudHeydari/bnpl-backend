# BNPL image build/verification; the local stack still runs BNPL on the host.
.DEFAULT_GOAL := image
ROOT := $(abspath ../../..)
include .env
.env:
	@umask 077; cp -n .env.example .env
.PHONY: image image-development image-production image-dbadmin-development image-dbadmin-production verify-docker-boundaries env
image: image-development
image-development image-production: image-%:
	docker build --target runtime --build-arg BUILD_ENV=$* -t "$(IMAGE_NAME):$(IMAGE_VERSION)-$*" -f "$(ROOT)/deploy/bnpl/Dockerfile" "$(ROOT)"
image-dbadmin-development image-dbadmin-production: image-dbadmin-%:
	docker build --target dbadmin --build-arg BUILD_ENV=$* -t "$(DBADMIN_IMAGE_NAME):$(IMAGE_VERSION)-$*" -f "$(ROOT)/deploy/bnpl/Dockerfile" "$(ROOT)"
verify-docker-boundaries:
	cd "$(ROOT)" && IMAGE_NAME="$(IMAGE_NAME)" DBADMIN_IMAGE_NAME="$(DBADMIN_IMAGE_NAME)" IMAGE_VERSION="$(IMAGE_VERSION)" sh scripts/verification/verify-docker-boundaries.sh
env:
	@sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1=<redacted>/p' .env
