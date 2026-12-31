#!/bin/bash
# 用假的系統指令跑安裝腳本，檢查它寫了哪些檔、下了哪些指令。  用法：sudo bash tests/install_pi.sh <安裝資料夾>
set -euo pipefail
SRC="$(cd "$1" && pwd)"; T="$(mktemp -d)"; mkdir -p "$T/bin" "$T/root/boot/firmware"
printf '[all]\ndtoverlay=vc4-kms-v3d\n' > "$T/root/boot/firmware/config.txt"
for c in nmcli raspi-config systemctl timedatectl useradd chown; do
  printf '#!/bin/sh\necho "%s $*" >> %s/calls\n' "$c" "$T" > "$T/bin/$c"
done
printf '#!/bin/sh\nprintf "\\t * managed\\n\\t * AP\\n"\n' > "$T/bin/iw"
chmod +x "$T"/bin/*
run(){ PATH="$T/bin:$PATH" ROOT="$T/root" SSID="測試熱點" PSK="abcd1234" bash "$SRC/install.sh"; }
check(){ if eval "$2"; then echo "通過：$1"; else echo "失敗：$1"; cat "$T/calls"; exit 1; fi; }
run; run
R="$T/root"; C="$T/calls"
check "程式裝到 /opt" "cmp -s '$SRC/plc-monitor' '$R/opt/plcmonitor/plc-monitor'"
check "服務啟動參數" "grep -q 'ExecStart=/opt/plcmonitor/plc-monitor -nobrowser -poweroff -data /var/lib/plcmonitor' '$R/etc/systemd/system/plcmonitor.service'"
check "服務單元格式" "sed 's#/opt/plcmonitor/plc-monitor#/bin/true#;s#User=plcmonitor#User=root#' '$R/etc/systemd/system/plcmonitor.service' > '$T/t.service' && systemd-analyze verify '$T/t.service'"
check "sudoers 格式正確且只開放關機" "visudo -cf '$R/etc/sudoers.d/plcmonitor' >/dev/null && [ \"\$(cat '$R/etc/sudoers.d/plcmonitor')\" = 'plcmonitor ALL=(root) NOPASSWD: /usr/sbin/poweroff' ]"
check "DS3231 設定只寫一次" "[ \$(grep -c '^dtoverlay=i2c-rtc,ds3231' '$R/boot/firmware/config.txt') = 1 ] && [ \$(grep -c '^dtparam=i2c_arm=on' '$R/boot/firmware/config.txt') = 1 ]"
check "網路孔固定 192.168.1.170" "grep -q 'con-name plc-eth ipv4.method manual ipv4.addresses 192.168.1.170/24' '$C'"
check "熱點 192.168.4.1" "grep -q 'ssid 測試熱點 802-11-wireless.mode ap .*ipv4.addresses 192.168.4.1/24' '$C'"
check "開啟 VNC" "grep -q 'raspi-config nonint do_vnc 0' '$C'"
check "服務設為開機啟動" "grep -q 'systemctl enable plcmonitor.service' '$C'"
: > "$C"; PATH="$T/bin:$PATH" bash "$R/usr/local/bin/plc-setip" 192.168.1.180
check "改 IP 指令" "grep -q 'modify plc-eth ipv4.addresses 192.168.1.180/24' '$C'"
check "改 IP 擋掉錯誤輸入" "! PATH='$T/bin:$PATH' bash '$R/usr/local/bin/plc-setip' abc >/dev/null"
printf '#!/bin/sh\nprintf "\\t * managed\\n"\n' > "$T/bin/iw"; : > "$C"
out="$(run)"
check "dongle 不支援 AP 時警告且不建熱點" "echo \"\$out\" | grep -q '不支援 AP' && ! grep -q 'con-name plc-ap' '$C'"
echo "安裝腳本測試全部通過"
