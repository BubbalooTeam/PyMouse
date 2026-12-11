@echo off
setlocal EnableExtensions EnableDelayedExpansion
cd /d "%~dp0"

rem ---------------------------------------------------------------------------
rem Paths and constants
rem ---------------------------------------------------------------------------
set "FONT_DIR=pymouse\assets\fonts"
set "EMOJI_DIR=%FONT_DIR%\emoji"
set "EMOJI_FILE=%EMOJI_DIR%\AppleColorEmoji-Linux.ttf"
set "SF_ZIP_URL=https://github.com/sahibjotsaggu/San-Francisco-Pro-Fonts/archive/refs/heads/master.zip"
set "EMOJI_URL=https://github.com/samuelngs/apple-emoji-ttf/releases/latest/download/AppleColorEmoji-Linux.ttf"
set "SF_FONTS=SF-Pro-Rounded-Black.otf SF-Pro-Rounded-Bold.otf SF-Pro-Rounded-Heavy.otf SF-Pro-Rounded-Regular.otf SF-Pro-Rounded-Semibold.otf"

echo.
echo  PyMouse - prepare
echo  =================
echo  Repository: %CD%
echo.

if not exist "pymouse\assets\assets.go" (
    echo [x] Run this script from the PyMouse repository root.
    if not defined PYMOUSE_NO_PAUSE pause
    exit /b 1
)

call :install_fonts
echo.
call :check_requirements
echo.
call :verify_build

echo.
echo [ok] Preparation finished.
echo Next steps:
echo   1. Edit .env ^(BOT_TOKEN, DATABASE_URI, OWNER_ID, LOG_CHANNEL_ID^).
echo   2. Run the bot with: go run .
echo.
if not defined PYMOUSE_NO_PAUSE pause
exit /b 0

rem ===========================================================================
rem Fonts
rem ===========================================================================
:install_fonts
if not exist "%FONT_DIR%" mkdir "%FONT_DIR%" >nul 2>&1
set "MISSING_SF="
set "MISSING_SF_COUNT=0"
for %%F in (%SF_FONTS%) do (
    if not exist "%FONT_DIR%\%%F" (
        set "MISSING_SF=!MISSING_SF! %%F"
        set /a MISSING_SF_COUNT+=1
    )
)
set "MISSING_EMOJI=0"
if not exist "%EMOJI_FILE%" set "MISSING_EMOJI=1"
if exist "%EMOJI_FILE%" for %%A in ("%EMOJI_FILE%") do if %%~zA EQU 0 set "MISSING_EMOJI=1"

if !MISSING_SF_COUNT! EQU 0 if !MISSING_EMOJI! EQU 0 (
    echo [ok] Card fonts are already in place.
    exit /b 0
)

echo Card fonts
if !MISSING_SF_COUNT! GTR 0 echo   Missing SF Pro Rounded:!MISSING_SF!
if !MISSING_EMOJI! EQU 1 echo   Missing Apple Color Emoji ^(optional, ~116 MB^)
echo.

call :ask "Download the missing fonts now?" y
if errorlevel 1 (
    echo [^^!] Skipping font downloads; system fallbacks will be used.
    call :font_fallbacks
    exit /b 0
)

set "FONT_TMP=%TEMP%\pymouse-fonts-%RANDOM%%RANDOM%"
mkdir "%FONT_TMP%" >nul 2>&1

if !MISSING_SF_COUNT! GTR 0 (
    echo Downloading SF Pro Rounded...
    call :download "%SF_ZIP_URL%" "%FONT_TMP%\sf.zip"
    if errorlevel 1 (
        echo [^^!] Could not download the SF Pro archive.
    ) else (
        call :extract_zip "%FONT_TMP%\sf.zip" "%FONT_TMP%\sf"
        if errorlevel 1 (
            echo [^^!] Could not extract the SF Pro archive.
        ) else (
            for %%F in (%SF_FONTS%) do (
                if not exist "%FONT_DIR%\%%F" (
                    if exist "%FONT_TMP%\sf\San-Francisco-Pro-Fonts-master\%%F" (
                        copy /y "%FONT_TMP%\sf\San-Francisco-Pro-Fonts-master\%%F" "%FONT_DIR%\%%F" >nul
                        echo [ok] Installed %%F
                    ) else (
                        echo [^^!] Could not find %%F in the archive.
                    )
                )
            )
        )
    )
)

if !MISSING_EMOJI! EQU 1 (
    echo Downloading Apple Color Emoji ^(~116 MB^)...
    call :download "%EMOJI_URL%" "%FONT_TMP%\AppleColorEmoji-Linux.ttf"
    if errorlevel 1 (
        echo [^^!] Could not download Apple Color Emoji ^(emoji will fall back to text^).
    ) else (
        if not exist "%EMOJI_DIR%" mkdir "%EMOJI_DIR%" >nul 2>&1
        move /y "%FONT_TMP%\AppleColorEmoji-Linux.ttf" "%EMOJI_FILE%" >nul
        if errorlevel 1 (
            echo [^^!] Could not move Apple Color Emoji into place.
        ) else (
            echo [ok] Installed Apple Color Emoji.
        )
    )
)

if exist "%FONT_TMP%" rmdir /s /q "%FONT_TMP%"
call :font_fallbacks
exit /b 0

:font_fallbacks
set "SYS_FONT="
if exist "%WINDIR%\Fonts\arial.ttf" set "SYS_FONT=%WINDIR%\Fonts\arial.ttf"
if not defined SYS_FONT if exist "%WINDIR%\Fonts\segoeui.ttf" set "SYS_FONT=%WINDIR%\Fonts\segoeui.ttf"
if not defined SYS_FONT if exist "%FONT_DIR%\arial.ttf" set "SYS_FONT=%FONT_DIR%\arial.ttf"

for %%F in (%SF_FONTS%) do (
    if not exist "%FONT_DIR%\%%F" (
        if defined SYS_FONT (
            copy /y "!SYS_FONT!" "%FONT_DIR%\%%F" >nul
            echo [^^!] SF Pro Rounded unavailable; using a system font for %%F.
        ) else (
            echo [x] No system font found for %%F.
        )
    )
)

if not exist "%EMOJI_FILE%" (
    set "SYS_EMOJI="
    if exist "%WINDIR%\Fonts\seguiemj.ttf" set "SYS_EMOJI=%WINDIR%\Fonts\seguiemj.ttf"
    if defined SYS_EMOJI (
        if not exist "%EMOJI_DIR%" mkdir "%EMOJI_DIR%" >nul 2>&1
        copy /y "!SYS_EMOJI!" "%EMOJI_FILE%" >nul
        echo [^^!] Apple Color Emoji unavailable; using the system emoji font.
    ) else (
        echo [^^!] No system emoji font found. Emoji will use the regular text font.
    )
)
exit /b 0

rem ===========================================================================
rem Runtime requirements
rem ===========================================================================
:check_requirements
echo Runtime requirements
set "MISSING_REQ="
set "MISSING_REQ_COUNT=0"
set "GO_OK=0"
set "MONGO_OK=0"
set "ENV_OK=0"

where go >nul 2>&1
if errorlevel 1 (
    set "MISSING_REQ=!MISSING_REQ! Go 1.27+;"
    set /a MISSING_REQ_COUNT+=1
    echo [^^!] Go 1.27+ ^(not installed^)
) else (
    go version | findstr /r /c:"go1.2[7-9]" /c:"go1.[3-9][0-9]" /c:"go[2-9]." >nul
    if errorlevel 1 (
        set "MISSING_REQ=!MISSING_REQ! Go 1.27+;"
        set /a MISSING_REQ_COUNT+=1
        echo [^^!] Go 1.27+ ^(installed version is too old^)
    ) else (
        set "GO_OK=1"
        for /f "tokens=3" %%V in ('go version') do echo [ok] Go %%V
    )
)

set "MONGO_OK=0"
where mongod >nul 2>&1
if not errorlevel 1 set "MONGO_OK=1"
where mongosh >nul 2>&1
if not errorlevel 1 set "MONGO_OK=1"
for /d %%D in ("%ProgramFiles%\MongoDB\Server\*") do if exist "%%D\bin\mongod.exe" set "MONGO_OK=1"
if exist ".env" (
    findstr /r /b /c:"DATABASE_URI=.*mongodb" ".env" >nul 2>&1
    if not errorlevel 1 set "MONGO_OK=1"
)
if !MONGO_OK! EQU 1 (
    echo [ok] MongoDB ^(local binary or DATABASE_URI^)
) else (
    set "MISSING_REQ=!MISSING_REQ! MongoDB;"
    set /a MISSING_REQ_COUNT+=1
    echo [^^!] MongoDB ^(no local install or DATABASE_URI^)
)

set "ENV_OK=0"
if exist ".env" (
    set "ENV_OK=1"
    for %%K in (BOT_TOKEN DATABASE_URI OWNER_ID LOG_CHANNEL_ID) do (
        findstr /r /b /c:"%%K=." ".env" >nul 2>&1
        if errorlevel 1 set "ENV_OK=0"
    )
    findstr /c:"YOUR_BOT_TOKEN" ".env" >nul 2>&1
    if not errorlevel 1 set "ENV_OK=0"
    findstr /c:"YOUR_MONGODB_CLUSTER_URI" ".env" >nul 2>&1
    if not errorlevel 1 set "ENV_OK=0"
    findstr /c:"1234567890" ".env" >nul 2>&1
    if not errorlevel 1 set "ENV_OK=0"
)
if !ENV_OK! EQU 1 (
    echo [ok] .env is configured
) else (
    set "MISSING_REQ=!MISSING_REQ! .env;"
    set /a MISSING_REQ_COUNT+=1
    echo [^^!] .env ^(missing or still has placeholder values^)
)

if !MISSING_REQ_COUNT! GTR 0 (
    echo.
    echo Required resources missing:!MISSING_REQ!
    call :ask "Download/install them now?" n
    if errorlevel 1 (
        echo [^^!] Skipping required resources.
    ) else (
        if !GO_OK! EQU 0 call :install_go
        if !MONGO_OK! EQU 0 call :install_mongo
        if !ENV_OK! EQU 0 call :create_env
    )
)

set "MEDIA_MISSING="
set "MEDIA_COUNT=0"
for %%T in (ffmpeg gallery-dl deno) do (
    where %%T >nul 2>&1
    if errorlevel 1 (
        set "MEDIA_MISSING=!MEDIA_MISSING! %%T"
        set /a MEDIA_COUNT+=1
        echo [^^!] %%T ^(optional^)
    ) else (
        echo [ok] %%T ^(optional^)
    )
)
if !MEDIA_COUNT! GTR 0 (
    echo.
    echo Optional media helpers missing:!MEDIA_MISSING!
    call :ask "Install the optional media helpers now?" n
    if not errorlevel 1 call :install_media
)
exit /b 0

:install_go
where winget >nul 2>&1
if errorlevel 1 (
    echo [x] winget not found. Install Go from https://go.dev/dl/ and re-run this script.
    start "" "https://go.dev/dl/"
    exit /b 1
)
echo Installing Go with winget...
winget install --id GoLang.Go -e --accept-source-agreements --accept-package-agreements
if errorlevel 1 (
    echo [x] Go installation failed. Install it from https://go.dev/dl/.
    exit /b 1
)
echo [ok] Go installed. Reopen the terminal so PATH is refreshed.
exit /b 0

:install_mongo
where winget >nul 2>&1
if errorlevel 1 (
    echo [x] winget not found. Install MongoDB from https://www.mongodb.com/try/download/community
    start "" "https://www.mongodb.com/try/download/community"
    exit /b 1
)
echo Installing MongoDB Community Server with winget...
winget install --id MongoDB.Server -e --accept-source-agreements --accept-package-agreements
if errorlevel 1 (
    echo [x] MongoDB installation failed. Install it from https://www.mongodb.com/try/download/community
    exit /b 1
)
echo [ok] MongoDB installed.
exit /b 0

:create_env
if exist ".env" exit /b 0
if not exist ".env.example" (
    echo [x] .env.example was not found; create .env manually.
    exit /b 1
)
copy /y ".env.example" ".env" >nul
echo [ok] Created .env from .env.example.
echo [^^!] Edit .env and fill in BOT_TOKEN, DATABASE_URI, OWNER_ID and LOG_CHANNEL_ID.
exit /b 0

:install_media
where winget >nul 2>&1
if not errorlevel 1 (
    where ffmpeg >nul 2>&1
    if errorlevel 1 winget install --id Gyan.FFmpeg -e --accept-source-agreements --accept-package-agreements
    where deno >nul 2>&1
    if errorlevel 1 winget install --id DenoLand.Deno -e --accept-source-agreements --accept-package-agreements
)
where gallery-dl >nul 2>&1
if errorlevel 1 (
    where pipx >nul 2>&1
    if not errorlevel 1 (
        pipx install gallery-dl
    ) else (
        python -m pip install --user gallery-dl
    )
)
exit /b 0

rem ===========================================================================
rem Build check
rem ===========================================================================
:verify_build
set "GO_EXE="
where go >nul 2>&1
if not errorlevel 1 (
    set "GO_EXE=go"
) else (
    if exist "%ProgramFiles%\Go\bin\go.exe" set "GO_EXE=%ProgramFiles%\Go\bin\go.exe"
)
if not defined GO_EXE (
    echo [^^!] Skipping build check: Go is not available.
    exit /b 0
)

echo Downloading Go modules...
"!GO_EXE!" mod download
if errorlevel 1 (
    echo [^^!] go mod download failed; skipping the build check.
    exit /b 0
)

echo Building the bot...
"!GO_EXE!" build ./...
if errorlevel 1 (
    echo [x] Build failed. Review the errors above.
    exit /b 1
)
echo [ok] Build succeeded. Run it with: go run .
exit /b 0

rem ===========================================================================
rem Helpers
rem ===========================================================================
:download
set "DL_URL=%~1"
set "DL_DEST=%~2"
powershell -NoProfile -ExecutionPolicy Bypass -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; $ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; Invoke-WebRequest -Uri $env:DL_URL -OutFile $env:DL_DEST -UseBasicParsing"
exit /b %ERRORLEVEL%

:extract_zip
set "ZIP_SRC=%~1"
set "ZIP_DEST=%~2"
if exist "%ZIP_DEST%" rmdir /s /q "%ZIP_DEST%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.IO.Compression.FileSystem; [System.IO.Compression.ZipFile]::ExtractToDirectory($env:ZIP_SRC, $env:ZIP_DEST)"
exit /b %ERRORLEVEL%

:ask
set "ASK_DEFAULT=%~2"
if /i "%ASK_DEFAULT%"=="n" (
    set "ASK_PROMPT= [y/N] "
) else (
    set "ASK_PROMPT= [Y/n] "
)
set "ASK_ANSWER="
set /p "ASK_ANSWER=%~1!ASK_PROMPT!"
if not defined ASK_ANSWER set "ASK_ANSWER=%ASK_DEFAULT%"
if /i "!ASK_ANSWER!"=="y" exit /b 0
if /i "!ASK_ANSWER!"=="yes" exit /b 0
if /i "!ASK_ANSWER!"=="s" exit /b 0
if /i "!ASK_ANSWER!"=="sim" exit /b 0
exit /b 1
