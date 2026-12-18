@echo off
setlocal
if "%ZIG%"=="" set "ZIG=%LOCALAPPDATA%\wuwei-tools\zig-x86_64-windows-0.16.0\zig.exe"
if not exist "%ZIG%" set "ZIG=zig"
"%ZIG%" cc -target x86_64-linux-musl %*
