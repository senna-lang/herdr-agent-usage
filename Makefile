.PHONY: test build tidy install-plugin install-hooks

test:
	go test ./...

.PHONY: verify-rate-limit-toast toast-scenarios toast-invariants toast-replay toast-mbt
verify-rate-limit-toast: toast-scenarios toast-invariants toast-mbt

toast-scenarios:
	@set -e; for suite in quint-specs/rate_limit_toast_test.qnt quint-specs/rate_limit_toast_save_first_test.qnt; do \
		quint typecheck "$$suite"; \
		quint test "$$suite" --backend typescript; \
	done

toast-invariants:
	quint verify quint-specs/rate_limit_toast_save_first.qnt --backend tlc \
		--invariants atMostOneToast noToastWithoutSave --verbosity 3 </dev/null

toast-replay:
	go test ./internal/ratelimit -run '^TestQuintSaveFirstReplay$$' -count=1

# Kit 0.2.0 can replay an unchecked regression and still exit 0.
define run-mbt
	@set -eu; \
	log=$$(mktemp "$${TMPDIR:-/tmp}/$(1)-mbt.XXXXXX"); \
	trap 'rm -f "$$log"' EXIT; \
	status=0; \
	npx --yes quint-mbt-kit@0.2.0 run $(1) --require-completion $(2) -- \
		$(3) >"$$log" 2>&1 || status=$$?; \
	cat "$$log"; \
	test "$$status" -eq 0 || exit "$$status"; \
	awk '/^[0-9]+ of [0-9]+ regression traces still fit the model$$/ { checked = ($$1 == $$3 && $$3 > 0) } \
		END { if (!checked) { print "Expected Quint to recheck every saved trace." > "/dev/stderr"; exit 1 } }' "$$log"
endef

toast-mbt:
	$(call run-mbt,rate-limit-toast,$(TOAST_MBT_ARGS),go test ./internal/ratelimit -run '^TestQuintSaveFirstKitReplay$$' -count=1)

.PHONY: verify-update-check update-check-scenarios update-check-invariants update-check-mbt
verify-update-check: update-check-scenarios update-check-invariants update-check-mbt

update-check-scenarios:
	quint typecheck quint-specs/update_check_test.qnt
	quint test quint-specs/update_check_test.qnt --backend typescript

update-check-invariants:
	quint verify quint-specs/update_check.qnt --backend tlc \
		--invariants noOverlappingFetches noFetchDuringCooldown --verbosity 3 </dev/null

update-check-mbt:
	$(call run-mbt,update-check,$(UPDATE_CHECK_MBT_ARGS),go test ./internal/updatecheck -run '^TestQuintUpdateCheckKitReplay$$' -count=1)

# --build always compiles from source and fails hard, so a broken tree is
# reported rather than papered over with a prebuilt release download. The
# herdr-plugin.toml [[build]] hook calls the same script with --in-tree.
build:
	bash bin/ensure-binary.sh --build
	chmod +x bin/*.sh

tidy:
	go mod tidy

# Link this tree into Herdr as the usagebar plugin (after make build).
install-plugin: build
	herdr plugin link .

# Install the local commit-msg hook so `git commit` is linted by
# conventionalcommit/commitlint before the commit is created. Requires Go
# 1.25+ on PATH. Pinned to v0.12.0 (the version audited against
# .commitlint.yaml); bump deliberately and re-run the audit.
#
# Side effect: `commitlint init` sets `core.hooksPath` to
# `.commitlint/hooks`, so any hooks already in `.git/hooks/` (pre-commit,
# pre-push, ...) stop running until you copy them under
# `.commitlint/hooks/` or unset `core.hooksPath`.
install-hooks:
	@CL=commitlint; \
	if ! command -v commitlint >/dev/null 2>&1 || ! commitlint --version 2>/dev/null | grep -q '0\.12\.0'; then \
	  echo "installing commitlint v0.12.0..."; \
	  go install github.com/conventionalcommit/commitlint@v0.12.0; \
	  CL="$$(go env GOPATH)/bin/commitlint"; \
	fi; \
	"$$CL" init; \
	echo "commit-msg hook installed. Try: git commit -m 'foo: bad'"
