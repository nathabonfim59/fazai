FAZAI_LIVE_UI=1 internal/ui/testdata/live-outputs.sh reading; echo "reading exit $?"
go vet ./cmd/... ./internal/... ; echo "vet exit $?"
go test ./cmd/fazai ./internal/ui/... ./internal/orchestrator 2>&1 | grep -v 'no test files'
go test -race ./internal/plugin ./internal/tools ./internal/ipc 2>&1; echo "tests exit $?"
