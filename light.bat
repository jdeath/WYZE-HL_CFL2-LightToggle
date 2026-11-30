@echo off
rem light.bat [on|off] [conf]   - conf = optional path to another camera.conf
rem prints ONE line: 1 = you asked for on (sent ok), 0 = you asked for off (sent ok),
rem                  ? reason = send failed.  exit level is always 0.
setlocal
set "OP=%1"
if "%OP%"=="on" goto run
if "%OP%"=="off" goto run
set "OP=on"
set "CONF=%1"
goto run2
:run
set "CONF=%2"
:run2
"%~dp0lght.exe" %OP% %CONF%
exit /b 0
