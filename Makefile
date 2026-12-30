.PHONY: verify contract guards manifests up init status forward backend-image frontend-image job-image

verify:
	go -C backend mod verify
	go -C backend vet ./...
	go -C backend build ./...
	pnpm --dir frontend install --frozen-lockfile
	pnpm --dir frontend exec vue-tsc --noEmit
contract:
	python3 backend/api/check.py
	python3 backend/api/export_mcp.py >/dev/null
guards:
	python3 -m compileall -q scripts deploy/job deploy/git
	bash -n scripts/build.sh
	sh -n deploy/k8s/init.sh
manifests:
	python3 scripts/kube.py validate
up init status forward:
	python3 scripts/kube.py $@
backend-image frontend-image job-image:
	./scripts/build.sh $(@:-image=) "$(TAG)"
