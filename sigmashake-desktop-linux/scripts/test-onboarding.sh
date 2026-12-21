#!/bin/bash
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

echo "== internal/daemon: TestOnboard_* =="
go test -v -count=1 ./internal/daemon -run 'TestOnboard_'

echo "== root package: TestAppGap_(GetInitPlan|RunInstall)|TestAppCov2_Startup =="
go test -v -count=1 -tags webkit2_41 . -run 'TestAppGap_(GetInitPlan|RunInstall)|TestAppCov2_Startup'
