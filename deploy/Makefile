# Index of per-app image build/push Makefiles under deploy/<app>/hamravesh/.
# No all-in-one publish target — each app/command stays separate.
# Provider layout: Hamravesh manifests live under hamravesh/; a future
# Arvan (or other) provider can add deploy/<app>/<provider>/ beside it.
#
# Built from this repo:
#   make -C bnpl/hamravesh image
#   make -C bnpl/hamravesh push-to-hamravesh
#   make -C bnpl/hamravesh image-dbadmin
#   make -C bnpl/hamravesh push-dbadmin-to-hamravesh
#   make -C gateway/hamravesh image
#   make -C gateway/hamravesh push-to-hamravesh
#   make -C infrastructure/hamravesh postgres-image
#   make -C infrastructure/hamravesh postgres-push-to-hamravesh
#   make -C infrastructure/hamravesh kafka-init-image
#   make -C infrastructure/hamravesh kafka-init-push-to-hamravesh
#
# External service images (tag/push only; no Dockerfile here):
#   make -C identity/hamravesh push-to-hamravesh
#   make -C customer/hamravesh push-to-hamravesh
#   make -C financial-core/hamravesh push-to-hamravesh
#   make -C notification/hamravesh push-to-hamravesh
#
# Override names/versions via env on any sub-make, e.g.:
#   make -C bnpl/hamravesh image TAG=v0.2.0-development BUILD_ENV=development
#   make -C infrastructure/hamravesh/postgres push-to-hamravesh TAG=v0.1.1

.DEFAULT_GOAL := help

.PHONY: help \
	bnpl-image bnpl-push-to-hamravesh bnpl-image-dbadmin bnpl-push-dbadmin-to-hamravesh \
	gateway-image gateway-push-to-hamravesh \
	postgres-image postgres-push-to-hamravesh \
	kafka-init-image kafka-init-push-to-hamravesh \
	loki-image loki-push-to-hamravesh \
	alloy-image alloy-push-to-hamravesh \
	grafana-image grafana-push-to-hamravesh \
	tempo-image tempo-push-to-hamravesh \
	bnpl-image-alloy bnpl-push-alloy-to-hamravesh \
	identity-push-to-hamravesh customer-push-to-hamravesh \
	financial-core-push-to-hamravesh notification-push-to-hamravesh

help:
	@printf '%s\n' \
		'Local: local-prepare, local-images, local-up, local-down, local-config, local-ps, local-logs, local-recreate' \
		'Per-app Makefiles live under each deploy/<app>/hamravesh/ directory.' \
		'Use separate image vs push-to-hamravesh commands (push never rebuilds).' \
		'' \
		'BNPL:' \
		'  make bnpl-image' \
		'  make bnpl-push-to-hamravesh' \
		'  make bnpl-image-alloy' \
		'  make bnpl-push-alloy-to-hamravesh' \
		'  make bnpl-image-dbadmin' \
		'  make bnpl-push-dbadmin-to-hamravesh' \
		'' \
		'Gateway / infra:' \
		'  make gateway-image' \
		'  make gateway-push-to-hamravesh' \
		'  make postgres-image' \
		'  make postgres-push-to-hamravesh' \
		'  make kafka-init-image' \
		'  make kafka-init-push-to-hamravesh' \
		'  make loki-image' \
		'  make loki-push-to-hamravesh' \
		'  make alloy-image' \
		'  make alloy-push-to-hamravesh' \
		'  make grafana-image' \
		'  make grafana-push-to-hamravesh' \
		'  make tempo-image' \
		'  make tempo-push-to-hamravesh' \
		'' \
		'External (push only; tag first if needed):' \
		'  make identity-push-to-hamravesh' \
		'  make customer-push-to-hamravesh' \
		'  make financial-core-push-to-hamravesh' \
		'  make notification-push-to-hamravesh'

bnpl-image:
	$(MAKE) -C bnpl/hamravesh image

bnpl-push-to-hamravesh:
	$(MAKE) -C bnpl/hamravesh push-to-hamravesh

bnpl-image-alloy:
	$(MAKE) -C bnpl/hamravesh image-alloy

bnpl-push-alloy-to-hamravesh:
	$(MAKE) -C bnpl/hamravesh push-alloy-to-hamravesh

bnpl-image-dbadmin:
	$(MAKE) -C bnpl/hamravesh image-dbadmin

bnpl-push-dbadmin-to-hamravesh:
	$(MAKE) -C bnpl/hamravesh push-dbadmin-to-hamravesh

gateway-image:
	$(MAKE) -C gateway/hamravesh image

gateway-push-to-hamravesh:
	$(MAKE) -C gateway/hamravesh push-to-hamravesh

postgres-image:
	$(MAKE) -C infrastructure/hamravesh postgres-image

postgres-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh postgres-push-to-hamravesh

kafka-init-image:
	$(MAKE) -C infrastructure/hamravesh kafka-init-image

kafka-init-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh kafka-init-push-to-hamravesh

loki-image:
	$(MAKE) -C infrastructure/hamravesh loki-image

loki-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh loki-push-to-hamravesh

alloy-image:
	$(MAKE) -C infrastructure/hamravesh alloy-image

alloy-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh alloy-push-to-hamravesh

grafana-image:
	$(MAKE) -C infrastructure/hamravesh grafana-image

grafana-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh grafana-push-to-hamravesh

tempo-image:
	$(MAKE) -C infrastructure/hamravesh tempo-image

tempo-push-to-hamravesh:
	$(MAKE) -C infrastructure/hamravesh tempo-push-to-hamravesh

identity-push-to-hamravesh:
	$(MAKE) -C identity/hamravesh push-to-hamravesh

customer-push-to-hamravesh:
	$(MAKE) -C customer/hamravesh push-to-hamravesh

financial-core-push-to-hamravesh:
	$(MAKE) -C financial-core/hamravesh push-to-hamravesh

notification-push-to-hamravesh:
	$(MAKE) -C notification/hamravesh push-to-hamravesh

.PHONY: local-prepare local-images local-up local-down local-config local-ps local-logs local-recreate
local-prepare local-images local-up local-down local-config local-ps local-logs local-recreate: local-%:
	$(MAKE) -C infrastructure/local $*
