#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

TARGET="${1:-ios}" # ios | iossimulator
APP_NAME="CamLogger"
BUNDLE_ID="${BUNDLE_ID:-com.rasul.camlogger}"
ICON_PATH="${ICON_PATH:-Icon.png}"
APP_BUNDLE="${APP_NAME}.app"

export PATH="$(go env GOPATH)/bin:$PATH"

if ! command -v fyne >/dev/null 2>&1; then
  echo "Ошибка: fyne CLI не найден. Установите его командой:"
  echo "  go install fyne.io/tools/cmd/fyne@latest"
  exit 1
fi

if ! xcodebuild -version >/dev/null 2>&1; then
  echo "Ошибка: Xcode не установлен или не выбран (активны только CommandLineTools)."
  echo "1. Установите Xcode из Mac App Store."
  echo "2. Выполните: sudo xcode-select -s /Applications/Xcode.app/Contents/Developer"
  echo "3. Выполните: sudo xcodebuild -runFirstLaunch"
  exit 1
fi

echo "==> Packaging ${APP_NAME} for ${TARGET} (${BUNDLE_ID})..."
PKG_ARGS=(-os "$TARGET" -app-id "$BUNDLE_ID" -name "$APP_NAME")
if [[ -f "$ICON_PATH" ]]; then
  PKG_ARGS+=(-icon "$ICON_PATH")
fi
fyne package "${PKG_ARGS[@]}"

PLIST="${APP_BUNDLE}/Info.plist"
if [[ ! -f "$PLIST" ]]; then
  echo "Ошибка: не найден ${PLIST} после fyne package"
  exit 1
fi

echo "==> Injecting CoreLocation, background driver alerts & Files permissions into ${PLIST}..."
/usr/libexec/PlistBuddy -c "Delete :NSLocationWhenInUseUsageDescription" "$PLIST" 2>/dev/null || true
/usr/libexec/PlistBuddy -c "Add :NSLocationWhenInUseUsageDescription string 'Приложение использует GPS и компас для записи координат и направления дорожных камер.'" "$PLIST"

/usr/libexec/PlistBuddy -c "Delete :NSLocationAlwaysAndWhenInUseUsageDescription" "$PLIST" 2>/dev/null || true
/usr/libexec/PlistBuddy -c "Add :NSLocationAlwaysAndWhenInUseUsageDescription string 'Для голосовых предупреждений о камерах в режиме Водитель (поверх навигатора и при выключенном экране) требуется фоновый доступ к GPS.'" "$PLIST"

/usr/libexec/PlistBuddy -c "Delete :UIBackgroundModes" "$PLIST" 2>/dev/null || true
/usr/libexec/PlistBuddy -c "Add :UIBackgroundModes array" "$PLIST"
/usr/libexec/PlistBuddy -c "Add :UIBackgroundModes:0 string location" "$PLIST"
/usr/libexec/PlistBuddy -c "Add :UIBackgroundModes:1 string audio" "$PLIST"

/usr/libexec/PlistBuddy -c "Delete :UIFileSharingEnabled" "$PLIST" 2>/dev/null || true
/usr/libexec/PlistBuddy -c "Add :UIFileSharingEnabled bool true" "$PLIST"

/usr/libexec/PlistBuddy -c "Delete :LSSupportsOpeningDocumentsInPlace" "$PLIST" 2>/dev/null || true
/usr/libexec/PlistBuddy -c "Add :LSSupportsOpeningDocumentsInPlace bool true" "$PLIST"

if [[ "$TARGET" == "iossimulator" ]]; then
  echo "==> Re-signing simulator bundle after Info.plist update..."
  codesign --force --sign - "$APP_BUNDLE"
  echo "==> Готово: ${APP_BUNDLE} для симулятора."
  echo "Запуск в открытом симуляторе:"
  echo "  xcrun simctl install booted \"${APP_BUNDLE}\""
  echo "  xcrun simctl launch booted \"${BUNDLE_ID}\""
  exit 0
fi

# Physical iOS device signing (Free Apple ID / Personal Team or Apple Developer profile).
find_profile() {
  local dirs=(
    "$HOME/Library/Developer/Xcode/UserData/Provisioning Profiles"
    "$HOME/Library/MobileDevice/Provisioning Profiles"
  )
  for d in "${dirs[@]}"; do
    [[ -d "$d" ]] || continue
    for prof in "$d"/*.mobileprovision; do
      [[ -f "$prof" ]] || continue
      if security cms -D -i "$prof" 2>/dev/null | grep -q "${BUNDLE_ID}"; then
        echo "$prof"
        return 0
      fi
    done
  done
  return 1
}

PROFILE_PATH="${PROVISIONING_PROFILE:-}"
if [[ -z "$PROFILE_PATH" ]]; then
  PROFILE_PATH="$(find_profile || true)"
fi

if [[ -z "$PROFILE_PATH" || ! -f "$PROFILE_PATH" ]]; then
  cat <<EOF

[!] Не найден Provisioning Profile для Bundle ID: ${BUNDLE_ID}
Для бесплатного Apple ID (Personal Team) выполните однократную настройку в Xcode:
  1. Откройте Xcode -> File -> New -> Project -> iOS App.
  2. Укажите Bundle Identifier: ${BUNDLE_ID}, Team: ваш Apple ID (Personal Team).
  3. Подключите iPhone 13 по кабелю, выберите его целью сборки и нажмите Run (Cmd+R) один раз.
  4. После этого Xcode сохранит профиль и сертификат; повторите ./scripts/package_ios.sh ios

(Либо передайте путь вручную: PROVISIONING_PROFILE=/path/to/profile.mobileprovision ./scripts/package_ios.sh ios)
EOF
  exit 2
fi

echo "==> Embedding provisioning profile: ${PROFILE_PATH}"
cp "$PROFILE_PATH" "${APP_BUNDLE}/embedded.mobileprovision"

TMP_PROFILE_PLIST="$(mktemp -t camlogger-prof.XXXXXX.plist)"
TMP_ENTITLEMENTS="$(mktemp -t camlogger-ent.XXXXXX.plist)"
trap 'rm -f "$TMP_PROFILE_PLIST" "$TMP_ENTITLEMENTS"' EXIT

security cms -D -i "$PROFILE_PATH" > "$TMP_PROFILE_PLIST"
/usr/libexec/PlistBuddy -x -c "Print :Entitlements" "$TMP_PROFILE_PLIST" > "$TMP_ENTITLEMENTS"

SIGN_ID="${CODESIGN_IDENTITY:-}"
if [[ -z "$SIGN_ID" ]]; then
  SIGN_ID="$(security find-identity -v -p codesigning | awk -F'"' '/Apple Development/ {print $2; exit}')"
fi

if [[ -z "$SIGN_ID" ]]; then
  echo "Ошибка: в Keychain не найден сертификат 'Apple Development'. Войдите в Apple ID в Xcode -> Settings -> Accounts."
  exit 3
fi

echo "==> Signing ${APP_BUNDLE} with '${SIGN_ID}'..."
codesign --force --sign "$SIGN_ID" --entitlements "$TMP_ENTITLEMENTS" --timestamp=none "$APP_BUNDLE"
codesign --verify --deep --strict "$APP_BUNDLE"

echo "==> Signed ${APP_BUNDLE} successfully!"
echo "Для установки на подключённый iPhone 13:"
echo "  xcrun devicectl list devices"
echo "  xcrun devicectl device install app --device <DEVICE_ID> \"${APP_BUNDLE}\""
echo "Или перетащите ${APP_BUNDLE} в Xcode -> Window -> Devices and Simulators -> Installed Apps."
