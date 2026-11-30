@echo off
rem status.bat [conf] - read the lamp. It prints ONE line:
rem   1 = lamp on     0 = lamp off     ? reason = state not read / bad config
rem exit level is always 0 (same as lght.exe); branch on the printed text, e.g.
rem   for /f "delims=" %%i in ('status.bat') do if "%%i"=="1" echo it is on
rem conf = optional path to another camera.conf (default: camera.conf here)
setlocal
if "%1"=="" (
  "%~dp0lght.exe" status
) else (
  "%~dp0lght.exe" status "%1"
)
exit /b 0
