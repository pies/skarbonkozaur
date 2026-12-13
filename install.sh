#!/bin/sh
# Build Skarbonkozaur (unless this is a downloaded build) and add it to the current user's apps.
# It runs from this folder.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
data="${XDG_DATA_HOME:-$HOME/.local/share}"
if [ -f "$here/main.go" ]; then
  "$here/build.sh" -o "$here/skarbonkozaur" .
fi
mkdir -p "$data/applications" "$data/icons/hicolor/scalable/apps"
cp "$here/data/local.pies.Skarbonkozaur.svg" "$data/icons/hicolor/scalable/apps/"
cat > "$data/applications/local.pies.Skarbonkozaur.desktop" <<DESKTOP
[Desktop Entry]
Name=Skarbonkozaur
Comment=Dokąd idą pieniądze: płatności z banków, kategorie, budżety
Keywords=skarbonkozaur;budżet;wydatki;bank;budget;expenses;
Exec="$here/skarbonkozaur" %U
Icon=local.pies.Skarbonkozaur
Type=Application
Categories=GNOME;GTK;Office;Finance;
StartupNotify=true
MimeType=x-scheme-handler/skarbonkozaur;x-scheme-handler/com.lidlplus.app;x-scheme-handler/com.kaufland.kaufland;x-scheme-handler/app;
DESKTOP
gtk-update-icon-cache -f -t -q "$data/icons/hicolor" 2>/dev/null || true
update-desktop-database -q "$data/applications" 2>/dev/null || true
# Bank logins come back as skarbonkozaur:// addresses.
xdg-mime default local.pies.Skarbonkozaur.desktop x-scheme-handler/skarbonkozaur 2>/dev/null || true
# Shop logins (Lidl Plus, Kaufland, Moja Biedronka) come back to their phone apps' addresses: open those here, unless
# something else already does.
for scheme in com.lidlplus.app com.kaufland.kaufland app; do
  if [ -z "$(xdg-mime query default "x-scheme-handler/$scheme" 2>/dev/null)" ]; then
    xdg-mime default local.pies.Skarbonkozaur.desktop "x-scheme-handler/$scheme" 2>/dev/null || true
  fi
done
echo "Installed. Start Skarbonkozaur from the app grid."
