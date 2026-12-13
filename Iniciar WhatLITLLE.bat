@echo off
cd /d "%~dp0"
if not exist "WhatLITLLE.exe" (
  echo Compilando WhatLITLLE nativo...
  set CGO_ENABLED=0
  go build -ldflags="-s -w -H=windowsgui" -o WhatLITLLE.exe .
)
start "" "WhatLITLLE.exe"
