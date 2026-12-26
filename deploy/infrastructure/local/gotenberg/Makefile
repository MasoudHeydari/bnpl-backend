# Local Gotenberg image lifecycle. Fonts are synced from the Go-embedded OFL
# assets before every build (fonts/ is gitignored).
#
#   make -C deploy/infrastructure/local/gotenberg image

IMAGE_VARIABLE := GOTENBERG_LOCAL_IMAGE
BASE_VARIABLE := GOTENBERG_BASE_IMAGE
BUILD_CONTEXT := .
FONT_SRC := $(abspath ../../../../pkg/adapter/infrastructure/pdf/fonts)

.DEFAULT_GOAL := image

include .env

.env:
	@umask 077; cp -n .env.example .env

.PHONY: env sync-fonts image print-image

env:
	@sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1=<redacted>/p' .env

sync-fonts:
	@mkdir -p fonts
	@cp -f "$(FONT_SRC)/Vazirmatn-Regular.ttf" fonts/Vazirmatn-Regular.ttf
	@cp -f "$(FONT_SRC)/Vazirmatn-Bold.ttf" fonts/Vazirmatn-Bold.ttf
	@cp -f "$(FONT_SRC)/OFL.txt" fonts/OFL.txt

image: sync-fonts
	docker build --build-arg BASE_IMAGE="$($(BASE_VARIABLE))" -t "$($(IMAGE_VARIABLE))" -f Dockerfile "$(BUILD_CONTEXT)"

print-image:
	@printf '%s\n' "$($(IMAGE_VARIABLE))"
