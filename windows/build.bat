@echo off
rem SPDX-FileCopyrightText: 2026 MesDrives contributors
rem SPDX-License-Identifier: GPL-3.0-only
rem
rem Creates MesDrives.exe on this PC. Only Go is needed for that. The texts have
rem no accents because old consoles can't show them.

setlocal
title Creation de MesDrives
cd /d "%~dp0"

echo.
echo  Creation de MesDrives.exe
echo  =========================
echo.

if not exist "..\rcbridge\go.mod" goto notextracted

set "GO="
for %%i in (go.exe) do set "GO=%%~$PATH:i"
if defined GO goto found
rem A new installation is only in the PATH after signing in again.
set "GO=%ProgramFiles%\Go\bin\go.exe"
if not exist "%GO%" goto nogo

:found
rem Always use the version of Go that was tested. It is downloaded if needed.
set "GOTOOLCHAIN=go1.27.5"
set "CGO_ENABLED=0"
set "GOOS=windows"
set "GOFLAGS="

echo  La premiere fois, le PC telecharge les composants necessaires :
echo  cela peut durer plusieurs minutes, sans rien afficher.
echo  Ne fermez pas cette fenetre.
echo.

"%GO%" build -tags desktop,production -trimpath -ldflags "-checklinkname=0 -s -w -H windowsgui" -o MesDrives.exe .
if errorlevel 1 goto failed

echo  C'est pret : MesDrives.exe est dans ce dossier.
echo  Si MesDrives etait deja ouverte, fermez-la avant de lancer la nouvelle.
echo.
if defined MESDRIVES_NO_PAUSE exit /b 0
explorer /select,"%CD%\MesDrives.exe"
pause
exit /b 0

:notextracted
echo  Il manque des fichiers.
echo  Faites un clic droit sur le fichier ZIP, puis "Extraire tout".
echo  Lancez ensuite build.bat depuis le dossier extrait.
goto stop

:nogo
echo  Go n'est pas installe sur ce PC.
echo  1. Ouvrez https://go.dev/dl/
echo  2. Telechargez la version "Microsoft Windows" et installez-la.
echo  3. Double-cliquez de nouveau sur build.bat.
goto stop

:failed
echo.
echo  La creation a echoue. Verifiez votre connexion a Internet, puis relancez
echo  build.bat. Si cela recommence, copiez le texte ci-dessus et envoyez-le a
echo  Claude.

:stop
echo.
if defined MESDRIVES_NO_PAUSE exit /b 1
pause
exit /b 1
