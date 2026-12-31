#!/bin/bash
# 三菱PLC監控系統 — 樹莓派安裝（Raspberry Pi OS 32 位元桌面版）
# 用法：sudo bash install.sh
# ROOT、SSID、PSK、ETH_IP 可用環境變數指定（ROOT 只給自動測試用）
set -euo pipefail
ROOT="${ROOT:-}"
ETH_IP="${ETH_IP:-192.168.1.170}"
AP_IP="${AP_IP:-192.168.4.1}"
HERE="$(cd "$(dirname "$0")" && pwd)"
warn(){ echo "⚠ $*"; WARN="${WARN:-}
⚠ $*"; }
[ -n "$ROOT" ] || [ "$(id -u)" = 0 ] || { echo "請用 sudo bash install.sh"; exit 1; }
[ -f "$HERE/plc-monitor" ] || { echo "找不到 plc-monitor 程式，請把整個資料夾複製過來"; exit 1; }

SSID="${SSID:-}"; PSK="${PSK:-}"
[ -n "$SSID" ] || read -rp "手機要看到的 WiFi 名稱 [PLC-Monitor]: " SSID
SSID="${SSID:-PLC-Monitor}"
while [ "${#PSK}" -lt 8 ]; do read -rsp "WiFi 密碼（至少 8 個字）: " PSK; echo; done

echo "== 安裝程式"
id plcmonitor >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin plcmonitor
mkdir -p "$ROOT/opt/plcmonitor" "$ROOT/var/lib/plcmonitor" "$ROOT/etc/systemd/system" "$ROOT/etc/sudoers.d" "$ROOT/usr/local/bin"
install -m 755 "$HERE/plc-monitor" "$ROOT/opt/plcmonitor/plc-monitor"
chown -R plcmonitor:plcmonitor "$ROOT/var/lib/plcmonitor"
cat > "$ROOT/etc/systemd/system/plcmonitor.service" <<EOF
[Unit]
Description=Mitsubishi PLC monitor
After=network.target

[Service]
User=plcmonitor
ExecStart=/opt/plcmonitor/plc-monitor -nobrowser -poweroff -data /var/lib/plcmonitor
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
echo "plcmonitor ALL=(root) NOPASSWD: /usr/sbin/poweroff" > "$ROOT/etc/sudoers.d/plcmonitor"
chmod 440 "$ROOT/etc/sudoers.d/plcmonitor"
cat > "$ROOT/usr/local/bin/plc-setip" <<'EOF'
#!/bin/bash
# 改網路孔的固定 IP，例如：sudo plc-setip 192.168.1.171
[[ "${1:-}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || { echo "用法：sudo plc-setip 192.168.1.171"; exit 1; }
nmcli connection modify plc-eth ipv4.addresses "$1/24" && nmcli connection up plc-eth && echo "網路孔 IP 已改為 $1"
EOF
chmod 755 "$ROOT/usr/local/bin/plc-setip"
systemctl daemon-reload
systemctl enable plcmonitor.service
systemctl restart plcmonitor.service

echo "== 時鐘模組 DS3231"
CFG="$ROOT/boot/firmware/config.txt"
[ -f "$CFG" ] || CFG="$ROOT/boot/config.txt"
if [ -f "$CFG" ]; then
  [ -f "$CFG.plc-backup" ] || cp "$CFG" "$CFG.plc-backup"
  grep -q '^dtparam=i2c_arm=on' "$CFG" || printf '\n[all]\ndtparam=i2c_arm=on\n' >> "$CFG"
  grep -q '^dtoverlay=i2c-rtc,ds3231' "$CFG" || printf '\n[all]\ndtoverlay=i2c-rtc,ds3231\n' >> "$CFG"
  systemctl disable fake-hwclock >/dev/null 2>&1 || true
else
  warn "找不到 config.txt，DS3231 沒有設定"
fi
timedatectl set-timezone Asia/Taipei || warn "時區沒有設定成功"

echo "== VNC"
raspi-config nonint do_vnc 0 || warn "VNC 沒有開成功，請到 sudo raspi-config → Interface Options → VNC 手動開啟"

echo "== 網路"
raspi-config nonint do_wifi_country TW || warn "WiFi 國家沒有設定成功"
nmcli connection delete plc-eth >/dev/null 2>&1 || true
nmcli connection add type ethernet ifname eth0 con-name plc-eth ipv4.method manual ipv4.addresses "$ETH_IP/24" \
  ipv4.never-default yes connection.autoconnect yes connection.autoconnect-priority 100
AP_OK=1
command -v iw >/dev/null 2>&1 && ! iw list 2>/dev/null | grep -qE '^\s*\* AP$' && AP_OK=0
if [ "$AP_OK" = 1 ]; then
  nmcli connection delete plc-ap >/dev/null 2>&1 || true
  nmcli connection add type wifi ifname wlan0 con-name plc-ap ssid "$SSID" 802-11-wireless.mode ap 802-11-wireless.band bg \
    ipv4.method shared ipv4.addresses "$AP_IP/24" wifi-sec.key-mgmt wpa-psk wifi-sec.psk "$PSK" \
    connection.autoconnect yes connection.autoconnect-priority 100
  nmcli connection up plc-ap || warn "WiFi 熱點沒有啟動，請確認 dongle 有插好，重開機後再看"
else
  warn "沒有找到可以當熱點的 WiFi 裝置（dongle 沒插、沒有驅動，或晶片不支援 AP 模式），熱點沒有設定"
fi
# 網路孔最後才切換，避免用網路遠端安裝時中途斷線
nmcli connection up plc-eth || warn "網路孔還沒接線，接上後會自動套用 $ETH_IP"

echo
echo "安裝完成。請重開機：sudo reboot"
echo "手機：連 WiFi「$SSID」後開 http://$AP_IP:8080"
echo "網路孔那一邊：http://$ETH_IP:8080"
[ -z "${WARN:-}" ] || echo "${WARN}"
