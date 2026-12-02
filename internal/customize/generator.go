package customize

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"piwinshrink/internal/bootfat"
	"piwinshrink/internal/partition"
	"piwinshrink/internal/sshclient"
)

// Settings mirrors Raspberry Pi Imager's OS Customisation options.
type Settings struct {
	Enabled          bool   `json:"enabled"`
	InitFormat       string `json:"initFormat,omitempty"` // "", "auto", "cloudinit-rpi", "cloudinit", "systemd"
	Hostname         string `json:"hostname"`
	Username         string `json:"username"`
	PasswordPlain    string `json:"passwordPlain,omitempty"` // Hashed immediately on save/apply, never persisted in plaintext
	PasswordCrypt    string `json:"passwordCrypt,omitempty"` // Persisted $5$ SHA-256 crypt hash
	PasswordlessSudo bool   `json:"passwordlessSudo"`
	WifiConfigured   bool   `json:"wifiConfigured"`
	WifiSSID         string `json:"wifiSsid"`
	WifiPassword     string `json:"wifiPassword,omitempty"`
	WifiCountry      string `json:"wifiCountry"`
	WifiHidden       bool   `json:"wifiHidden"`
	SSHEnabled       bool   `json:"sshEnabled"`
	SSHPasswordAuth  bool   `json:"sshPasswordAuth"` // true = password auth, false = public-key only
	SSHAuthorizedKey string `json:"sshAuthorizedKey"`
	Timezone         string `json:"timezone"`
	KeyboardLayout   string `json:"keyboardLayout"`
	EnableI2C        bool   `json:"enableI2C"`
	EnableSPI        bool   `json:"enableSPI"`
	Enable1Wire      bool   `json:"enable1Wire"`
	EnableSerial     bool   `json:"enableSerial"`
}

// DefaultSettings returns sensible DACH/European defaults for quick Raspberry Pi headless setup.
func DefaultSettings() Settings {
	return Settings{
		Enabled:          false,
		InitFormat:       "auto",
		Hostname:         "raspberrypi",
		Username:         "pi",
		PasswordlessSudo: true,
		WifiCountry:      "AT",
		SSHEnabled:       true,
		SSHPasswordAuth:  true,
		Timezone:         "Europe/Vienna",
		KeyboardLayout:   "de",
	}
}

func settingsFilePath() string {
	return filepath.Join(sshclient.LaunchDir(), "piwinshrink-customisation.json")
}

// LoadSaved reads persisted OS Customisation settings (or returns DefaultSettings if none saved yet).
func LoadSaved() Settings {
	p := settingsFilePath()
	b, err := os.ReadFile(p)
	if err != nil {
		return DefaultSettings()
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return DefaultSettings()
	}
	return s
}

// Save persists OS Customisation settings locally (converting any plaintext user password into $5$ hash first).
func Save(s Settings) (Settings, error) {
	if strings.TrimSpace(s.PasswordPlain) != "" {
		s.PasswordCrypt = HashPasswordSHA256Crypt(s.PasswordPlain)
		s.PasswordPlain = ""
	}
	p := settingsFilePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return s, err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return s, err
	}
	return s, os.WriteFile(p, b, 0o600)
}

func (s *Settings) resolvedPasswordCrypt() string {
	if strings.TrimSpace(s.PasswordPlain) != "" {
		return HashPasswordSHA256Crypt(s.PasswordPlain)
	}
	return strings.TrimSpace(s.PasswordCrypt)
}

func (s *Settings) hasAnyContent() bool {
	return s.Enabled && (strings.TrimSpace(s.Hostname) != "" ||
		strings.TrimSpace(s.Username) != "" ||
		s.resolvedPasswordCrypt() != "" ||
		(s.WifiConfigured && strings.TrimSpace(s.WifiSSID) != "") ||
		s.SSHEnabled ||
		strings.TrimSpace(s.Timezone) != "" ||
		strings.TrimSpace(s.KeyboardLayout) != "" ||
		s.EnableI2C || s.EnableSPI || s.Enable1Wire || s.EnableSerial)
}

// ApplyToDiskOrImage detects the boot FAT partition on rw (an open .img file or raw locked SD card)
// and writes either cloud-init (user-data, meta-data, network-config) or systemd (firstrun.sh) customisation.
func ApplyToDiskOrImage(rw bootfat.ReadWriterAt, s Settings, catalogInitFormat string, logFn func(string)) (string, error) {
	if !s.hasAnyContent() {
		return "none", nil
	}

	tbl, err := partition.ReadTableFromReaderAt(rw, 0)
	if err != nil {
		return "", fmt.Errorf("Partitionstabelle fuer OS-Customisation unlesbar: %w", err)
	}
	if len(tbl.Partitions) == 0 {
		return "", fmt.Errorf("keine Boot-Partition fuer OS-Customisation gefunden")
	}
	bootStart := tbl.Partitions[0].StartByte

	format := resolveInitFormat(rw, bootStart, s.InitFormat, catalogInitFormat)
	if logFn != nil {
		logFn(fmt.Sprintf("Wende OS-Customisation im Format %q auf Boot-Partition (Offset %d) an...", format, bootStart))
	}

	var cmdlineTokens []string
	cc := sanitiseCountryCode(s.WifiCountry)
	if cc != "" && (s.WifiConfigured || strings.TrimSpace(s.WifiSSID) != "") {
		cmdlineTokens = append(cmdlineTokens, "cfg80211.ieee80211_regdom="+cc)
	}

	switch format {
	case "cloudinit", "cloudinit-rpi":
		hasCcRpi := format == "cloudinit-rpi"
		instanceID := fmt.Sprintf("piwinshrink-%d", time.Now().UnixMilli())
		metaData := fmt.Sprintf("instance-id: %s\n", instanceID)
		userData := GenerateCloudInitUserData(s, hasCcRpi)
		netCfg := GenerateCloudInitNetworkConfig(s)

		if err := bootfat.WriteFile(rw, bootStart, "meta-data", []byte(metaData)); err != nil {
			return "", fmt.Errorf("Schreiben von meta-data fehlgeschlagen: %w", err)
		}
		if userData != "" {
			if err := bootfat.WriteFile(rw, bootStart, "user-data", []byte(userData)); err != nil {
				return "", fmt.Errorf("Schreiben von user-data fehlgeschlagen: %w", err)
			}
		}
		if netCfg != "" {
			if err := bootfat.WriteFile(rw, bootStart, "network-config", []byte(netCfg)); err != nil {
				return "", fmt.Errorf("Schreiben von network-config fehlgeschlagen: %w", err)
			}
		}
		cmdlineTokens = append(cmdlineTokens, "ds=nocloud;i="+instanceID)
		if err := bootfat.AppendCmdlineParams(rw, bootStart, strings.Join(cmdlineTokens, " ")); err != nil {
			// Ubuntu cloud images may not have Raspberry Pi's cmdline.txt (they read user-data directly via NoCloud)
			if logFn != nil {
				logFn(fmt.Sprintf("Hinweis: cmdline.txt Update uebersprungen (%v)", err))
			}
		}

	default: // "systemd" (firstrun.sh — Raspberry Pi OS Bookworm & Legacy)
		script := GenerateSystemdFirstRunScript(s)
		if err := bootfat.WriteFile(rw, bootStart, "firstrun.sh", []byte(script)); err != nil {
			return "", fmt.Errorf("Schreiben von firstrun.sh fehlgeschlagen: %w", err)
		}
		cmdlineTokens = append(cmdlineTokens,
			"systemd.run=/boot/firstrun.sh",
			"systemd.run_success_action=reboot",
			"systemd.unit=kernel-command-line.target",
		)
		if err := bootfat.AppendCmdlineParams(rw, bootStart, strings.Join(cmdlineTokens, " ")); err != nil {
			return "", fmt.Errorf("cmdline.txt konnte fuer firstrun.sh nicht aktualisiert werden: %w", err)
		}
		if err := applyConfigTxtInterfaces(rw, bootStart, s); err != nil && logFn != nil {
			logFn(fmt.Sprintf("Hinweis: config.txt Interface-Update uebersprungen (%v)", err))
		}
	}

	return format, nil
}

func resolveInitFormat(rw bootfat.ReadWriterAt, bootStart uint64, preferred, catalogFmt string) string {
	if catalogFmt == "cloudinit-rpi" || catalogFmt == "cloudinit" || catalogFmt == "systemd" {
		return catalogFmt
	}
	if preferred == "cloudinit-rpi" || preferred == "cloudinit" || preferred == "systemd" {
		return preferred
	}
	// Auto-detect by inspecting existing files in the FAT boot partition!
	// Raspberry Pi OS Trixie & Ubuntu ship `user-data` / `meta-data` on the boot partition out-of-the-box!
	if files, err := bootfat.ListRootFiles(rw, bootStart); err == nil {
		for _, f := range files {
			lf := strings.ToLower(f)
			if lf == "user-data" || lf == "network-config" {
				return "cloudinit-rpi"
			}
		}
	}
	return "systemd"
}

// GenerateCloudInitUserData creates `#cloud-config` YAML matching official rpi-imager 2026 behavior.
func GenerateCloudInitUserData(s Settings, hasCcRpi bool) string {
	var b strings.Builder
	line := func(l string) { b.WriteString(l); b.WriteByte('\n') }

	hostname := strings.TrimSpace(s.Hostname)
	if hostname != "" {
		line(`hostname: "` + yamlEscape(hostname) + `"`)
		line("manage_etc_hosts: true")
		line("packages:")
		line("- avahi-daemon")
		line("")
		line("apt:")
		line("  preserve_sources_list: true")
		line("  conf: |")
		line("    Acquire {")
		line(`      Check-Date "false";`)
		line("    };")
		line("")
	}

	tz := strings.TrimSpace(s.Timezone)
	if tz != "" {
		line(`timezone: "` + yamlEscape(tz) + `"`)
	}

	kb := strings.TrimSpace(s.KeyboardLayout)
	if kb != "" {
		line("keyboard:")
		line("  model: pc105")
		line(`  layout: "` + yamlEscape(kb) + `"`)
	}

	userPass := s.resolvedPasswordCrypt()
	userName := strings.TrimSpace(s.Username)
	keys := splitSSHKeys(s.SSHAuthorizedKey)
	hasUserCreds := userName != "" && userPass != ""
	hasSSHKeys := s.SSHEnabled && len(keys) > 0

	effUser := userName
	if effUser == "" {
		effUser = "pi"
	}

	if hasUserCreds || hasSSHKeys || userName != "" {
		line("user:")
		line(`  name: "` + yamlEscape(effUser) + `"`)
		line("  shell: /bin/bash")
		if userPass != "" {
			line("  lock_passwd: false")
			line(`  passwd: "` + yamlEscape(userPass) + `"`)
		} else if hasSSHKeys {
			line("  lock_passwd: true")
		}
		if hasSSHKeys {
			line("  ssh_authorized_keys:")
			for _, k := range keys {
				line(`    - "` + yamlEscape(k) + `"`)
			}
		}
		if s.PasswordlessSudo {
			line("  sudo: ALL=(ALL) NOPASSWD:ALL")
		} else {
			line("  sudo: null")
		}
		line("")
	}

	if s.SSHEnabled {
		if s.SSHPasswordAuth && len(keys) == 0 {
			line("ssh_pwauth: true")
		} else if len(keys) > 0 && !s.SSHPasswordAuth {
			line("ssh_pwauth: false")
		} else if s.SSHPasswordAuth {
			line("ssh_pwauth: true")
		}
	}

	if hasCcRpi && (s.EnableI2C || s.EnableSPI || s.Enable1Wire || s.EnableSerial) {
		line("rpi:")
		line("  interfaces:")
		if s.EnableI2C {
			line("    i2c: true")
		}
		if s.EnableSPI {
			line("    spi: true")
		}
		if s.Enable1Wire {
			line("    onewire: true")
		}
		if s.EnableSerial {
			line("    serial: true")
		}
	}

	cc := sanitiseCountryCode(s.WifiCountry)
	needsWifiUnblock := cc != "" && (!s.WifiConfigured || strings.TrimSpace(s.WifiSSID) == "")
	needsSudoRuncmd := s.PasswordlessSudo && (hasUserCreds || hasSSHKeys)

	if s.SSHEnabled || needsSudoRuncmd || needsWifiUnblock {
		line("")
		line("runcmd:")
		if s.SSHEnabled {
			line("  - [ systemctl, enable, --now, ssh ]")
		}
		if needsSudoRuncmd {
			sudoFile := "/etc/sudoers.d/010_" + effUser + "-nopasswd"
			cmd1 := fmt.Sprintf("echo %s >%s", shellQuote(effUser+" ALL=(ALL) NOPASSWD:ALL"), shellQuote(sudoFile))
			cmd2 := fmt.Sprintf("chmod 0440 %s", shellQuote(sudoFile))
			line(`  - [ sh, -c, "` + yamlEscape(cmd1) + `" ]`)
			line(`  - [ sh, -c, "` + yamlEscape(cmd2) + `" ]`)
		}
		if needsWifiUnblock {
			line("  - [ rfkill, unblock, wifi ]")
			line(`  - [ sh, -c, "for f in /var/lib/systemd/rfkill/*:wlan; do echo 0 > \"$f\"; done" ]`)
		}
	}

	body := b.String()
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return "#cloud-config\nmanage_resolv_conf: false\n\n" + body
}

// GenerateCloudInitNetworkConfig creates cloud-init v2 network-config YAML for Wi-Fi + eth0 DHCP.
func GenerateCloudInitNetworkConfig(s Settings) string {
	ssid := strings.TrimSpace(s.WifiSSID)
	if !s.WifiConfigured || ssid == "" {
		return ""
	}
	var b strings.Builder
	line := func(l string) { b.WriteString(l); b.WriteByte('\n') }

	line("network:")
	line("  version: 2")
	line("  ethernets:")
	line("    eth0:")
	line("      dhcp4: true")
	line("      dhcp6: true")
	line("      optional: true")
	line("  wifis:")
	line("    wlan0:")
	line("      dhcp4: true")
	if cc := sanitiseCountryCode(s.WifiCountry); cc != "" {
		line(`      regulatory-domain: "` + yamlEscape(cc) + `"`)
	}
	line("      access-points:")
	line(`        "` + yamlEscape(ssid) + `":`)
	if s.WifiHidden {
		line("          hidden: true")
	}
	psk := stripCRLF(s.WifiPassword)
	if psk == "" {
		line("          auth:")
		line("            key-management: none")
	} else {
		line(`          password: "` + yamlEscape(psk) + `"`)
	}
	line("      optional: true")
	return b.String()
}

// GenerateSystemdFirstRunScript creates firstrun.sh compatible with Raspberry Pi OS Bookworm & Bullseye.
func GenerateSystemdFirstRunScript(s Settings) string {
	var b strings.Builder
	line := func(l string) { b.WriteString(l); b.WriteByte('\n') }

	line("#!/bin/sh")
	line("")
	line("set +e")
	line("")

	hostname := stripCRLF(strings.TrimSpace(s.Hostname))
	if hostname != "" {
		line("IMAGER_HOSTNAME=" + shellQuote(hostname))
		line(`CURRENT_HOSTNAME=$(cat /etc/hostname | tr -d " \t\n\r")`)
		line("if [ -f /usr/lib/raspberrypi-sys-mods/imager_custom ]; then")
		line(`   /usr/lib/raspberrypi-sys-mods/imager_custom set_hostname "$IMAGER_HOSTNAME"`)
		line("else")
		line(`   echo "$IMAGER_HOSTNAME" >/etc/hostname`)
		line(`   IMAGER_HOSTNAME_SED=$(printf '%s' "$IMAGER_HOSTNAME" | sed -e 's/[\\/&]/\\&/g')`)
		line(`   sed -i "s/127.0.1.1.*$CURRENT_HOSTNAME/127.0.1.1\t$IMAGER_HOSTNAME_SED/g" /etc/hosts`)
		line("fi")
	}

	line("FIRSTUSER=$(getent passwd 1000 | cut -d: -f1)")
	line("FIRSTUSERHOME=$(getent passwd 1000 | cut -d: -f6)")

	keys := splitSSHKeys(s.SSHAuthorizedKey)
	if s.SSHEnabled && len(keys) > 0 {
		var keyArgs strings.Builder
		for _, k := range keys {
			keyArgs.WriteByte(' ')
			keyArgs.WriteString(shellQuote(k))
		}
		line("if [ -f /usr/lib/raspberrypi-sys-mods/imager_custom ]; then")
		line("   /usr/lib/raspberrypi-sys-mods/imager_custom enable_ssh -k" + keyArgs.String())
		line("else")
		line(`   install -o "$FIRSTUSER" -m 700 -d "$FIRSTUSERHOME/.ssh"`)
		line(`   cat > "$FIRSTUSERHOME/.ssh/authorized_keys" <<'PWS_SSHEOF'`)
		for _, k := range keys {
			line(k)
		}
		line("PWS_SSHEOF")
		line(`   chown "$FIRSTUSER:$FIRSTUSER" "$FIRSTUSERHOME/.ssh/authorized_keys"`)
		line(`   chmod 600 "$FIRSTUSERHOME/.ssh/authorized_keys"`)
		if !s.SSHPasswordAuth {
			line("   echo 'PasswordAuthentication no' >>/etc/ssh/sshd_config")
		}
		line("   systemctl enable ssh")
		line("fi")
	} else if s.SSHEnabled {
		line("if [ -f /usr/lib/raspberrypi-sys-mods/imager_custom ]; then")
		line("   /usr/lib/raspberrypi-sys-mods/imager_custom enable_ssh")
		line("else")
		line("   systemctl enable ssh")
		line("fi")
	}

	userName := strings.TrimSpace(s.Username)
	userPass := s.resolvedPasswordCrypt()
	effUser := userName
	if effUser == "" {
		effUser = "pi"
	}

	if userName != "" || userPass != "" || len(keys) > 0 {
		line("IMAGER_USER=" + shellQuote(effUser))
		if userPass != "" {
			line("IMAGER_PASS=" + shellQuote(userPass))
		}
		line(`IMAGER_USER_SED=$(printf '%s' "$IMAGER_USER" | sed -e 's/[\\/&]/\\&/g')`)
		line("if [ -f /usr/lib/userconf-pi/userconf ]; then")
		line(`   /usr/lib/userconf-pi/userconf "$IMAGER_USER" ` + shellQuote(userPass))
		line("else")
		if userPass != "" {
			line(`   echo "$FIRSTUSER:$IMAGER_PASS" | chpasswd -e`)
		}
		line(`   if [ "$FIRSTUSER" != "$IMAGER_USER" ]; then`)
		line(`      usermod -l "$IMAGER_USER" "$FIRSTUSER"`)
		line(`      usermod -m -d "/home/$IMAGER_USER" "$IMAGER_USER"`)
		line(`      groupmod -n "$IMAGER_USER" "$FIRSTUSER"`)
		line("   fi")
		line("fi")
	}

	if s.PasswordlessSudo && (userName != "" || userPass != "" || len(keys) > 0) {
		sudoFile := "/etc/sudoers.d/010_" + effUser + "-nopasswd"
		line("echo " + shellQuote(effUser+" ALL=(ALL) NOPASSWD:ALL") + " >" + shellQuote(sudoFile))
		line("chmod 0440 " + shellQuote(sudoFile))
	}

	ssid := stripCRLF(strings.TrimSpace(s.WifiSSID))
	psk := stripCRLF(s.WifiPassword)
	cc := sanitiseCountryCode(s.WifiCountry)
	if s.WifiConfigured && ssid != "" {
		line("if [ -f /usr/lib/raspberrypi-sys-mods/imager_custom ]; then")
		wlanCmd := "   /usr/lib/raspberrypi-sys-mods/imager_custom set_wlan"
		if s.WifiHidden {
			wlanCmd += " -h"
		}
		if psk != "" {
			wlanCmd += " -p"
		}
		wlanCmd += " " + shellQuote(ssid) + " " + shellQuote(psk) + " " + shellQuote(cc)
		line(wlanCmd)
		line("else")
		line("   cat >/etc/wpa_supplicant/wpa_supplicant.conf <<'PWS_WPAEOF'")
		if cc != "" {
			line("country=" + cc)
		}
		line("ctrl_interface=DIR=/var/run/wpa_supplicant GROUP=netdev")
		line("ap_scan=1")
		line("update_config=1")
		line("network={")
		if s.WifiHidden {
			line("\tscan_ssid=1")
		}
		line(fmt.Sprintf("\tssid=%q", ssid))
		if psk == "" {
			line("\tkey_mgmt=NONE")
		} else {
			line("\tkey_mgmt=WPA-PSK SAE")
			line(fmt.Sprintf("\tpsk=%q", psk))
			line("\tieee80211w=1")
		}
		line("}")
		line("PWS_WPAEOF")
		line("   chmod 600 /etc/wpa_supplicant/wpa_supplicant.conf")
		line("   rfkill unblock wifi")
		line("fi")
	}

	tz := strings.TrimSpace(s.Timezone)
	kb := strings.TrimSpace(s.KeyboardLayout)
	if tz != "" || kb != "" {
		line("if [ -f /usr/lib/raspberrypi-sys-mods/imager_custom ]; then")
		if kb != "" {
			line("   /usr/lib/raspberrypi-sys-mods/imager_custom set_keymap " + shellQuote(kb))
		}
		if tz != "" {
			line("   /usr/lib/raspberrypi-sys-mods/imager_custom set_timezone " + shellQuote(tz))
		}
		line("fi")
	}

	line("rm -f /boot/firstrun.sh /boot/firmware/firstrun.sh")
	line("sed -i 's| systemd.run.*||g' /boot/cmdline.txt 2>/dev/null || true")
	line("sed -i 's| systemd.run.*||g' /boot/firmware/cmdline.txt 2>/dev/null || true")
	line("exit 0")
	return b.String()
}

func applyConfigTxtInterfaces(rw bootfat.ReadWriterAt, bootStart uint64, s Settings) error {
	if !s.EnableI2C && !s.EnableSPI && !s.Enable1Wire && !s.EnableSerial {
		return nil
	}
	existing, err := bootfat.ReadFile(rw, bootStart, "config.txt")
	if err != nil {
		return err
	}
	txt := string(existing)
	var add []string
	if s.EnableI2C && !strings.Contains(txt, "\ndtparam=i2c_arm=on") {
		add = append(add, "dtparam=i2c_arm=on")
	}
	if s.EnableSPI && !strings.Contains(txt, "\ndtparam=spi=on") {
		add = append(add, "dtparam=spi=on")
	}
	if s.Enable1Wire && !strings.Contains(txt, "\ndtoverlay=w1-gpio") {
		add = append(add, "dtoverlay=w1-gpio")
	}
	if s.EnableSerial && !strings.Contains(txt, "\nenable_uart=1") {
		add = append(add, "enable_uart=1")
	}
	if len(add) == 0 {
		return nil
	}
	if !strings.HasSuffix(txt, "\n") {
		txt += "\n"
	}
	txt += "\n# PiWinShrink Customisation\n" + strings.Join(add, "\n") + "\n"
	return bootfat.WriteFile(rw, bootStart, "config.txt", []byte(txt))
}

func splitSSHKeys(raw string) []string {
	var out []string
	for _, l := range strings.Split(raw, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

var countryRe = regexp.MustCompile(`^[A-Z]{2}$`)

func sanitiseCountryCode(cc string) string {
	u := strings.ToUpper(strings.TrimSpace(cc))
	if countryRe.MatchString(u) {
		return u
	}
	return ""
}

func stripCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", "")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func yamlEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
