@echo off
rem Builds ArcModManager.exe. Needs Go 1.22 or later from https://go.dev/dl
cd /d "%~dp0"
where go >nul 2>nul || (echo Go is not installed. Get it from https://go.dev/dl and run this again. & pause & exit /b 1)
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -H windowsgui" -o ArcModManager.exe . || (echo The build failed. & pause & exit /b 1)
echo Built ArcModManager.exe
pause
