# BNPL Gotenberg image with offline Vazirmatn (SIL OFL 1.1) for Persian PDF.
#
# Chromium lives only in this infrastructure image — never in the BNPL runtime.
# Pin the upstream tag explicitly; do not use :latest.
#
#   make -C deploy/infrastructure/local/gotenberg image

ARG BASE_IMAGE=docker.arvancloud.ir/gotenberg/gotenberg:8.20.1
FROM ${BASE_IMAGE}

USER root

RUN mkdir -p /usr/local/share/fonts/truetype/vazirmatn \
	&& mkdir -p /usr/local/share/fonts/truetype/vazirmatn-license

COPY --chmod=644 fonts/Vazirmatn-Regular.ttf fonts/Vazirmatn-Bold.ttf \
	/usr/local/share/fonts/truetype/vazirmatn/

COPY --chmod=644 fonts/OFL.txt \
	/usr/local/share/fonts/truetype/vazirmatn-license/OFL.txt

RUN fc-cache -f \
	&& chown -R gotenberg:gotenberg /usr/local/share/fonts/truetype/vazirmatn \
		/usr/local/share/fonts/truetype/vazirmatn-license

USER gotenberg

# Hardened defaults for agreement rendering. Callers upload all assets; Chromium
# must not reach private or public networks. Unused LibreOffice routes stay off.
ENV CHROMIUM_ALLOW_LIST="^file:///tmp/|^data:|^about:blank$" \
	API_DISABLE_DOWNLOAD_FROM=true \
	WEBHOOK_DISABLE=true \
	CHROMIUM_DISABLE_JAVASCRIPT=true \
	CHROMIUM_DISABLE_WEB_SECURITY=false \
	CHROMIUM_IGNORE_CERTIFICATE_ERRORS=false \
	LIBREOFFICE_DISABLE_ROUTES=true \
	API_ENABLE_DEBUG_ROUTE=false \
	API_BODY_LIMIT=15MB

EXPOSE 3000
