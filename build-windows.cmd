@echo off
setlocal
cd /D "%~dp0"
set "out=build\SimDeck-Windows-x64"
if not exist "%out%" mkdir "%out%"
go run github.com/akavel/rsrc@v0.10.2 -arch amd64 -ico native\SimDeck.ico -o cmd\desktop\resource_windows_amd64.syso
if errorlevel 1 exit /b 1
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0
go build -buildvcs=false -trimpath -ldflags="-s -w -H windowsgui" -o "%out%\SimDeck.exe" ./cmd/desktop
if errorlevel 1 exit /b 1
del cmd\desktop\resource_windows_amd64.syso
go build -buildvcs=false -trimpath -ldflags="-s -w" -o "%out%\simfleet.exe" ./cmd/simfleet
if errorlevel 1 exit /b 1
for /f "usebackq delims=" %%F in ("release\docs.txt") do (
  call :copydoc "%%F"
  if errorlevel 1 exit /b 1
)
echo Built: %out%\SimDeck.exe
exit /b 0

:copydoc
set "doc=%~1"
set "doc=%doc:/=\%"
for %%D in ("%out%\%doc%") do if not exist "%%~dpD" mkdir "%%~dpD"
copy /Y "%doc%" "%out%\%doc%" >nul
exit /b %errorlevel%
