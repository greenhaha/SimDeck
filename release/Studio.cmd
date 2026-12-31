@echo off
setlocal
cd /D "%~dp0"
simdeck.exe studio %*
if errorlevel 1 pause
