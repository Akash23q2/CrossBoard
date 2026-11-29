$ErrorActionPreference = "Stop"

go build -o crossboard.exe .
if ($LASTEXITCODE -ne 0) {
    exit $LASTEXITCODE
}
