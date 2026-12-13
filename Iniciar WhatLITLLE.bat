@echo off
title WhatLITLLE
cd /d "%~dp0"
if not exist "WhatLITLLE.exe" (
  echo Compilando WhatLITLLE...
  set CGO_ENABLED=0
  go build -ldflags="-s -w" -o WhatLITLLE.exe .
)
WhatLITLLE.exe
pause
