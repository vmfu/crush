@echo off
rem Crush for Windows 7: configuration and data live next to this script,
rem nothing is fetched, and the console backend is detected automatically
rem (LEGACY_CONSOLE=force or off overrides it).
setlocal
set "CRUSH_GLOBAL_CONFIG=%~dp0config"
set "CRUSH_GLOBAL_DATA=%~dp0data"
set "CRUSH_DISABLE_PROVIDER_AUTO_UPDATE=1"
set "CRUSH_DISABLE_DEFAULT_PROVIDERS=1"
set "CRUSH_DISABLE_METRICS=1"
if not exist "%CRUSH_GLOBAL_DATA%" mkdir "%CRUSH_GLOBAL_DATA%"

set "CRUSH_EXE=%~dp0crush-386.exe"
if defined PROCESSOR_ARCHITEW6432 set "CRUSH_EXE=%~dp0crush-amd64.exe"
if "%PROCESSOR_ARCHITECTURE%"=="AMD64" set "CRUSH_EXE=%~dp0crush-amd64.exe"
if not exist "%CRUSH_EXE%" set "CRUSH_EXE=%~dp0crush.exe"

"%CRUSH_EXE%" %*
exit /b %ERRORLEVEL%
