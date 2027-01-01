IMAGE_VARIABLE := POSTGRES_LOCAL_IMAGE
BASE_VARIABLE := POSTGRES_BASE_IMAGE
BUILD_CONTEXT := .
include ../../../common/make/service.mk

DB_DOCKER_VOLUME_NAME ?= bnpl-backend_postgres_data_bnpl

.PHONY: clean-db
clean-db:
	@test "$(CONFIRM)" = yes || { echo "Destructive: use CONFIRM=yes only after backup" >&2; exit 1; }
	docker compose --project-directory "$(abspath ../../../..)" --env-file "$(abspath ../../../..)/deploy/.env" -f "$(abspath ../../../..)/docker-compose.local.yml" rm -sf db
	docker volume rm "$(DB_DOCKER_VOLUME_NAME)"
