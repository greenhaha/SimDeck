@echo off
setlocal
cd /D "%~dp0"
set "CGO_ENABLED=0"
go run ./cmd/simdeck studio %*
