(function () {
  const dict = {
    de: {
      brand_sub: "Imager • Shrinker • SSH",
      nav_write: "1. Image schreiben",
      nav_shrink: "2. Image verkleinern",
      nav_backup: "3. SD-Karte sichern",
      nav_cust: "4. Customisation",
      nav_term: "5. SSH Terminal",
      badge_on: "Aktiv",
      badge_off: "Aus",
      badge_live: "Live",
      badge_offline: "Offline",

      // View 1: Write
      w_src_title: "Betriebssystem / Quell-Image",
      w_btn_catalog: "Raspberry Pi OS Download",
      w_btn_local: "Lokale Image-Datei",
      w_search_ph: "Suche (z. B. Trixie, Lite, Bookworm, Ubuntu)…",
      w_dev_all: "Alle Pi-Modelle",
      w_dev_pi5: "Raspberry Pi 5",
      w_dev_pi4: "Raspberry Pi 4 / 400",
      w_dev_pi3: "Raspberry Pi 3",
      w_dev_pi02: "Pi Zero 2 W",
      w_reload_title: "Katalog neu laden",
      w_loading_cat: "Lade offiziellen Raspberry-Pi-OS-Katalog…",
      w_drop_title: "Lokale .img, .img.zst, .img.xz oder .img.gz hier ablegen",
      w_drop_sub: "oder klicken, um Datei im Explorer zu wählen",
      w_btn_browse: "Auswählen",
      w_sd_title: "Ziel-SD-Karte",
      w_sd_safe: "Sicherung aktiv: Interne & externe Festplatten sind gesperrt",
      btn_refresh: "Aktualisieren",
      w_admin_warn: "Für den direkten SD-Schreibzugriff werden Administratorrechte benötigt.",
      btn_elevate: "Als Admin starten",
      w_sd_searching: "Suche nach echten SD-Karten-Laufwerken…",
      w_opt_title: "Schreib-Optionen & Kapazitätsprüfung",
      w_btn_jump_cust: "SSH / WLAN konfigurieren →",
      w_space_idle: "Wähle Image & SD-Karte zur Speicherplatzprüfung…",
      w_chk_custom: "<b>OS-Customisation anwenden</b> (Hostname, SSH, Benutzer/Passwort, WLAN automatisch setzen)",
      w_chk_verify: "<b>Nach dem Schreiben verifizieren</b> (SHA-256 Sektor-Prüfung gegen Schreibfehler)",

      // View 2: Shrink
      s_src_title: "Quell-Image auswählen & Vorschau",
      s_drop_title: ".img, .img.xz, .img.gz oder .img.zst hier ablegen",
      s_drop_sub: "Volle Unterstützung für Raspberry Pi OS Bookworm & Trixie (ohne WSL)",
      s_btn_browse: "Datei wählen",
      s_lbl_cur: "Aktuell",
      s_lbl_used: "ext4 Belegt",
      s_lbl_est: "Prognose",
      s_opt_title: "Ausgabe & PiShrink-Einstellungen",
      s_chk_inplace: "<b>In-Place verkleinern</b> (Originaldatei direkt ändern – benötigt fast keinen Zusatzplatz!)",
      s_lbl_out: "Ziel-Image (.img):",
      s_out_ph: "Wird automatisch vorgeschlagen…",
      s_lbl_comp: "Multi-Core Komprimierung nach dem Verkleinern:",
      comp_none: "Keine (.img)",
      s_chk_keep: "Unkomprimierte .img Datei zusätzlich behalten",
      s_chk_expand: "<b>Auto-Expand beim ersten Booten</b> (volle SD-Kartengröße im Pi automatisch nutzen)",
      s_chk_clean: "<b>System bereinigen (-p)</b> (APT-Cache, alte Logs & /tmp entfernen)",
      s_chk_zero: "<b>Freispeicher nullen (zerofree)</b> (maximale Kompressionsrate für Archive)",
      s_chk_anon: "<b>Image anonymisieren</b> (.bash_history & SSH-Host-Keys zurücksetzen)",
      s_chk_repair: "<b>Erweiterte Dateisystemreparatur (-r)</b>",
      s_chk_custom: "<b>OS-Customisation (SSH/WLAN/User)</b> direkt in das geschrumpfte Image einbetten",

      // View 3: Backup
      b_src_title: "Quell-SD-Karte (Read-Only Backup)",
      b_sd_safe: "Nur echte SD-Wechselmedien – Festplatten sind ausgeblendet",
      b_admin_warn: "Für das direkte Auslesen einer SD-Karte werden Administratorrechte benötigt.",
      b_sd_searching: "Suche nach SD-Karten-Laufwerken…",
      b_chk_smart: "<b>Smart-Read:</b> Nur bis zum Ende der letzten Partition lesen (deutlich schneller)",
      b_opt_title: "Backup-Zieldatei & Speicherplatzprüfung",
      b_lbl_out: "Zieldatei für das geschrumpfte Backup (.img):",
      b_space_idle: "Bitte SD-Karte und Zieldatei wählen…",
      b_lbl_comp: "Anschließende Multi-Core Komprimierung:",
      b_chk_expand: "<b>Auto-Expand beim ersten Booten aktivieren</b>",
      b_chk_clean: "<b>System bereinigen (-p)</b> (Logs, APT-Cache & /tmp im Backup leeren)",
      b_chk_zero: "<b>Freispeicher nullen (zerofree)</b>",

      // View 4: Customisation
      c_left_title: "Allgemein, Benutzer & WLAN",
      c_chk_enabled: "<b>Customisation aktiv</b>",
      c_lbl_host: "Hostname (.local):",
      c_lbl_init: "Init-Format:",
      c_init_auto: "Automatisch (Trixie cloud-init / Bookworm firstrun)",
      c_init_rpi: "Raspberry Pi cloud-init (Trixie / neu)",
      c_init_sysd: "systemd firstrun.sh (Bookworm / Legacy)",
      c_init_ubuntu: "Standard cloud-init (Ubuntu Server)",
      c_lbl_user: "Benutzername:",
      c_lbl_pass: "Passwort",
      c_pass_saved: "(Gespeichert)",
      c_pass_ph: "Neues Passwort eingeben…",
      c_chk_sudo: "Passwortloses <code>sudo</code> für diesen Benutzer erlauben",
      c_chk_wifi: "<b>WLAN (Wi-Fi) voreinstellen</b>",
      c_lbl_ssid: "WLAN SSID (Netzwerkname):",
      c_ssid_ph: "MeinWLAN",
      c_lbl_wpass: "WLAN Passwort:",
      c_wpass_ph: "WPA2 / WPA3 Schlüssel",
      c_lbl_wcc: "WLAN-Ländercode (RegDom):",
      c_chk_whidden: "Verstecktes WLAN (Hidden SSID)",
      c_right_title: "SSH-Key-Generator, Sprache & Schnittstellen",
      btn_save: "Speichern",
      c_chk_ssh: "<b>SSH-Dienst aktivieren</b> (Fernzugriff über Port 22)",
      c_chk_sshpw: "Passwort-Authentifizierung für SSH erlauben",
      c_lbl_pubkey: "SSH Public-Key (<code>authorized_keys</code>):",
      c_btn_genkey: "⚡ SSH-Key generieren",
      c_btn_loadpub: ".pub laden",
      c_lbl_tz: "Zeitzone:",
      c_lbl_kb: "Tastaturlayout:",
      c_lbl_iface: "Raspberry Pi Hardware-Schnittstellen aktivieren:",
      c_chk_sync: "<b>Beim Speichern auch als Login-Profil im SSH-Terminal anlegen</b>",
      c_saved_msg: "Einstellungen & SSH-Profil gespeichert!",

      // View 5: SSH Terminal
      t_hosts_title: "Gespeicherte Pi-Zugänge",
      t_btn_new: "+ Neu",
      t_hosts_empty: "Noch keine Zugänge in piwinshrink-hosts.json.",
      t_lbl_name: "Anzeigename:",
      t_name_ph: "Mein Raspberry Pi",
      t_lbl_user: "Benutzer:",
      t_lbl_host: "Hostname / IP-Adresse:",
      t_host_ph: "raspberrypi.local oder 192.168.1.50",
      t_lbl_port: "Port:",
      t_lbl_auth: "Anmeldeart:",
      t_auth_pw: "Passwort",
      t_auth_key: "SSH Private-Key",
      t_lbl_pw: "SSH Passwort:",
      t_pw_ph: "Passwort für Login…",
      t_lbl_keyfile: "Private-Key Datei:",
      t_btn_genkey: "⚡ Neu generieren",
      t_btn_save: "Zugang speichern",
      t_btn_del: "Löschen",
      t_btn_conn: "Verbinden →",
      t_badge_disc: "GETRENNT",
      t_badge_conn: "VERBUNDEN",
      t_title_disc: "Kein Raspberry Pi verbunden",
      t_btn_clear: "Leeren",
      t_btn_disc: "Trennen",

      // Footer & Log
      f_btn_log: "Protokoll",
      f_btn_cancel: "Abbrechen",
      f_tag_done: "FERTIG",
      f_done_title: "Vorgang abgeschlossen!",
      f_btn_explorer: "Im Explorer zeigen",
      f_btn_next: "Weiter",
      log_title: "Live-Prozessprotokoll",
      log_close: "Schließen ✕",

      // Dynamic messages
      d_cat_err: "Katalog konnte nicht geladen werden: ",
      d_cat_empty: "Keine passenden Raspberry-Pi-Images für diesen Filter.",
      d_cached: "Im Cache",
      d_sd_none: "Keine SD-Karte erkannt. Bitte SD-Kartenleser mit eingelegter Karte anschließen.",
      d_sd_drive: "SD-Laufwerk",
      d_not_shrinkable: "Nicht verkleinerbar",
      d_savings: "~{pct}% Ersparnis",
      d_term_welcome: "PiWinShrink SSH Terminal — Bereit fuer Raspberry Pi Login (Passwort oder Ed25519 Key).",
      d_auth_key_tag: "SSH-KEY",
      d_auth_pw_tag: "PASSWORT",
      d_term_need_host: "Bitte zuerst Hostname oder IP-Adresse eingeben (z. B. raspberrypi.local).",
      d_term_connecting: "Verbinde mit",
      d_term_conn_err: "Verbindungsfehler",
      d_keygen_ok: "Keypaar erzeugt: {path} (+ .pub eingetragen)",
      d_keygen_term1: "Neues Ed25519 Keypaar erzeugt:",
      d_keygen_term2: "Public-Key wurde auch in Tab 4 (Customisation) eingetragen.",

      // Footer dynamic
      st_term_on: "Interaktive SSH-Verbindung aktiv (xterm-256color).",
      st_term_off: "Wähle links einen gespeicherten Pi-Zugang oder gib Host/IP zum Verbinden ein.",
      btn_term_disc: "Verbindung trennen",
      btn_term_conn: "SSH Verbinden",
      st_cust_info: "Headless-Einstellungen für SSH, Key-Generator, Benutzer, WLAN und Schnittstellen.",
      btn_cust_save: "Einstellungen speichern",
      st_write_admin: "Für das Beschreiben einer SD-Karte bitte oben 'Als Admin starten' klicken.",
      st_write_nospace: "Nicht genügend Speicherplatz für diesen Vorgang.",
      st_write_pick: "Bitte links ein Raspberry-Pi-Image und rechts eine SD-Karte auswählen.",
      st_write_ready: "Bereit: {src} -> PhysicalDrive{drv}",
      btn_write_idle: "Auf SD-Karte schreiben",
      btn_write_go: "Jetzt auf SD-Karte schreiben",
      st_shrink_nospace: "Nicht genügend freier Festplattenspeicher für diesen Modus.",
      st_shrink_pick: "Bitte eine .img / .img.xz / .img.zst Datei auswählen oder hineinziehen.",
      st_shrink_ready: "Bereit zum Verkleinern: {file}",
      btn_shrink_idle: "Image verkleinern",
      btn_shrink_go: "Image jetzt verkleinern",
      btn_shrink_comp: "Verkleinern & komprimieren ({comp})",
      st_backup_admin: "Für das Auslesen einer SD-Karte bitte oben 'Als Admin starten' klicken.",
      st_backup_nospace: "Nicht genügend Speicherplatz auf dem Ziellaufwerk.",
      st_backup_pick: "Bitte eine SD-Karte und einen Zieldateipfad auswählen.",
      st_backup_ready: "Bereit: PhysicalDrive{drv} -> {out}",
      btn_backup_idle: "SD-Karte sichern & schrumpfen",
      btn_backup_go: "SD-Karte einlesen & verkleinern",
      run_write: "Bereite Schreibvorgang auf SD-Karte vor…",
      run_shrink: "Starte PiShrink-Pipeline…",
      run_backup: "Lese SD-Karte ein und verkleinere Image…",
    },

    en: {
      brand_sub: "Imager • Shrinker • SSH",
      nav_write: "1. Write Image",
      nav_shrink: "2. Shrink Image",
      nav_backup: "3. Backup SD Card",
      nav_cust: "4. Customisation",
      nav_term: "5. SSH Terminal",
      badge_on: "Active",
      badge_off: "Off",
      badge_live: "Live",
      badge_offline: "Offline",

      // View 1: Write
      w_src_title: "Operating System / Source Image",
      w_btn_catalog: "Raspberry Pi OS Download",
      w_btn_local: "Local Image File",
      w_search_ph: "Search (e.g. Trixie, Lite, Bookworm, Ubuntu)…",
      w_dev_all: "All Pi Models",
      w_dev_pi5: "Raspberry Pi 5",
      w_dev_pi4: "Raspberry Pi 4 / 400",
      w_dev_pi3: "Raspberry Pi 3",
      w_dev_pi02: "Pi Zero 2 W",
      w_reload_title: "Reload OS catalog",
      w_loading_cat: "Loading official Raspberry Pi OS catalog…",
      w_drop_title: "Drop local .img, .img.zst, .img.xz or .img.gz file here",
      w_drop_sub: "or click to browse for an image file",
      w_btn_browse: "Browse",
      w_sd_title: "Target SD Card",
      w_sd_safe: "Safety Guard Active: Internal & external hard drives are locked",
      btn_refresh: "Refresh",
      w_admin_warn: "Administrator privileges are required for raw SD card write access.",
      btn_elevate: "Relaunch as Admin",
      w_sd_searching: "Scanning for genuine SD card drives…",
      w_opt_title: "Write Options & Capacity Check",
      w_btn_jump_cust: "Configure SSH / Wi-Fi →",
      w_space_idle: "Select an image & SD card to verify available disk space…",
      w_chk_custom: "<b>Apply OS Customisation</b> (preconfigure hostname, SSH, user/password, Wi-Fi)",
      w_chk_verify: "<b>Verify after writing</b> (SHA-256 sector check against flash corruption)",

      // View 2: Shrink
      s_src_title: "Select Source Image & Preview",
      s_drop_title: "Drop .img, .img.xz, .img.gz or .img.zst file here",
      s_drop_sub: "Full support for Raspberry Pi OS Bookworm & Trixie (no WSL needed)",
      s_btn_browse: "Select File",
      s_lbl_cur: "Current",
      s_lbl_used: "ext4 Used",
      s_lbl_est: "Estimated",
      s_opt_title: "Output & PiShrink Options",
      s_chk_inplace: "<b>Shrink In-Place</b> (modify original file directly – requires almost zero extra disk space!)",
      s_lbl_out: "Output Image (.img):",
      s_out_ph: "Suggested automatically…",
      s_lbl_comp: "Multi-Core Compression after Shrinking:",
      comp_none: "None (.img)",
      s_chk_keep: "Keep uncompressed .img file as well",
      s_chk_expand: "<b>Auto-expand rootfs on first boot</b> (automatically use full SD card capacity on Pi)",
      s_chk_clean: "<b>Clean system (-p)</b> (purge APT cache, old logs & /tmp)",
      s_chk_zero: "<b>Zero free space (zerofree)</b> (maximum compression ratio for archives)",
      s_chk_anon: "<b>Anonymize image</b> (clear .bash_history & reset SSH host keys)",
      s_chk_repair: "<b>Force advanced filesystem repair (-r)</b>",
      s_chk_custom: "<b>Embed OS Customisation (SSH/Wi-Fi/User)</b> directly into shrunk image",

      // View 3: Backup
      b_src_title: "Source SD Card (Read-Only Backup)",
      b_sd_safe: "Genuine removable SD media only – hard drives are hidden",
      b_admin_warn: "Administrator privileges are required to read raw SD cards.",
      b_sd_searching: "Scanning for SD card readers…",
      b_chk_smart: "<b>Smart-Read:</b> Read only up to the end of the last partition (much faster)",
      b_opt_title: "Backup Output File & Disk Space Check",
      b_lbl_out: "Target file for shrunk backup (.img):",
      b_space_idle: "Select an SD card and output file path…",
      b_lbl_comp: "Multi-Core Compression after Shrinking:",
      b_chk_expand: "<b>Enable Auto-Expand on first boot</b>",
      b_chk_clean: "<b>Clean system (-p)</b> (clear logs, APT cache & /tmp inside backup)",
      b_chk_zero: "<b>Zero free space (zerofree)</b>",

      // View 4: Customisation
      c_left_title: "General, User & Wi-Fi",
      c_chk_enabled: "<b>Customisation enabled</b>",
      c_lbl_host: "Hostname (.local):",
      c_lbl_init: "Init Format:",
      c_init_auto: "Automatic (Trixie cloud-init / Bookworm firstrun)",
      c_init_rpi: "Raspberry Pi cloud-init (Trixie / modern)",
      c_init_sysd: "systemd firstrun.sh (Bookworm / Legacy)",
      c_init_ubuntu: "Standard cloud-init (Ubuntu Server)",
      c_lbl_user: "Username:",
      c_lbl_pass: "Password",
      c_pass_saved: "(Saved)",
      c_pass_ph: "Enter new password…",
      c_chk_sudo: "Allow passwordless <code>sudo</code> for this user",
      c_chk_wifi: "<b>Preconfigure Wi-Fi (WLAN)</b>",
      c_lbl_ssid: "Wi-Fi SSID (Network Name):",
      c_ssid_ph: "MyHomeWiFi",
      c_lbl_wpass: "Wi-Fi Password:",
      c_wpass_ph: "WPA2 / WPA3 passphrase",
      c_lbl_wcc: "Wi-Fi Country Code (RegDom):",
      c_chk_whidden: "Hidden Wi-Fi network (Hidden SSID)",
      c_right_title: "SSH Key Generator, Locale & Interfaces",
      btn_save: "Save",
      c_chk_ssh: "<b>Enable SSH Service</b> (remote access on port 22)",
      c_chk_sshpw: "Allow password authentication for SSH",
      c_lbl_pubkey: "SSH Public Key (<code>authorized_keys</code>):",
      c_btn_genkey: "⚡ Generate SSH Key",
      c_btn_loadpub: "Load .pub",
      c_lbl_tz: "Timezone:",
      c_lbl_kb: "Keyboard Layout:",
      c_lbl_iface: "Enable Raspberry Pi Hardware Interfaces:",
      c_chk_sync: "<b>Also save as login profile in SSH Terminal</b>",
      c_saved_msg: "Settings & SSH profile saved!",

      // View 5: SSH Terminal
      t_hosts_title: "Saved Pi Connections",
      t_btn_new: "+ New",
      t_hosts_empty: "No saved connections in piwinshrink-hosts.json yet.",
      t_lbl_name: "Display Name:",
      t_name_ph: "My Raspberry Pi",
      t_lbl_user: "Username:",
      t_lbl_host: "Hostname / IP Address:",
      t_host_ph: "raspberrypi.local or 192.168.1.50",
      t_lbl_port: "Port:",
      t_lbl_auth: "Authentication:",
      t_auth_pw: "Password",
      t_auth_key: "SSH Private Key",
      t_lbl_pw: "SSH Password:",
      t_pw_ph: "Login password…",
      t_lbl_keyfile: "Private Key File:",
      t_btn_genkey: "⚡ Generate New",
      t_btn_save: "Save Profile",
      t_btn_del: "Delete",
      t_btn_conn: "Connect →",
      t_badge_disc: "DISCONNECTED",
      t_badge_conn: "CONNECTED",
      t_title_disc: "No Raspberry Pi connected",
      t_btn_clear: "Clear",
      t_btn_disc: "Disconnect",

      // Footer & Log
      f_btn_log: "Log",
      f_btn_cancel: "Cancel",
      f_tag_done: "DONE",
      f_done_title: "Operation completed!",
      f_btn_explorer: "Show in File Manager",
      f_btn_next: "Continue",
      log_title: "Live Process Log",
      log_close: "Close ✕",

      // Dynamic messages
      d_cat_err: "Failed to load OS catalog: ",
      d_cat_empty: "No matching Raspberry Pi images for this filter.",
      d_cached: "Cached",
      d_sd_none: "No SD card detected. Please insert an SD card into your card reader.",
      d_sd_drive: "SD Drive",
      d_not_shrinkable: "Not shrinkable",
      d_savings: "~{pct}% saved",
      d_term_welcome: "PiWinShrink SSH Terminal — Ready for Raspberry Pi login (Password or Ed25519 Key).",
      d_auth_key_tag: "SSH-KEY",
      d_auth_pw_tag: "PASSWORD",
      d_term_need_host: "Please enter a hostname or IP address first (e.g. raspberrypi.local).",
      d_term_connecting: "Connecting to",
      d_term_conn_err: "Connection error",
      d_keygen_ok: "Key pair generated: {path} (+ .pub inserted)",
      d_keygen_term1: "Generated new Ed25519 key pair:",
      d_keygen_term2: "Public key was also added to Tab 4 (Customisation).",

      // Footer dynamic
      st_term_on: "Interactive SSH session active (xterm-256color).",
      st_term_off: "Select a saved Pi profile on the left or enter Host/IP to connect.",
      btn_term_disc: "Disconnect SSH",
      btn_term_conn: "Connect SSH",
      st_cust_info: "Headless presets for SSH, key generator, user, Wi-Fi, and hardware interfaces.",
      btn_cust_save: "Save Settings",
      st_write_admin: "Please click 'Relaunch as Admin' above to write to a physical SD card.",
      st_write_nospace: "Insufficient disk/SD capacity for this operation.",
      st_write_pick: "Please select a Raspberry Pi image on the left and an SD card on the right.",
      st_write_ready: "Ready: {src} -> PhysicalDrive{drv}",
      btn_write_idle: "Write to SD Card",
      btn_write_go: "Write to SD Card Now",
      st_shrink_nospace: "Insufficient free disk space for this mode.",
      st_shrink_pick: "Please select or drop an .img / .img.xz / .img.zst file.",
      st_shrink_ready: "Ready to shrink: {file}",
      btn_shrink_idle: "Shrink Image",
      btn_shrink_go: "Shrink Image Now",
      btn_shrink_comp: "Shrink & Compress ({comp})",
      st_backup_admin: "Please click 'Relaunch as Admin' above to read from a physical SD card.",
      st_backup_nospace: "Insufficient free space on target drive.",
      st_backup_pick: "Please select an SD card and an output file path.",
      st_backup_ready: "Ready: PhysicalDrive{drv} -> {out}",
      btn_backup_idle: "Backup & Shrink SD Card",
      btn_backup_go: "Read & Shrink SD Card",
      run_write: "Preparing SD card write operation…",
      run_shrink: "Starting PiShrink pipeline…",
      run_backup: "Reading SD card and shrinking image…",
    },
  };

  function detectDefaultLang() {
    try {
      const saved = localStorage.getItem("piwinshrink_lang");
      if (saved === "de" || saved === "en") return saved;
    } catch (_) {}
    const nav = (navigator.language || navigator.userLanguage || "en").toLowerCase();
    return nav.startsWith("de") ? "de" : "en";
  }

  const I18N = {
    lang: detectDefaultLang(),
    listeners: [],

    t(key, vars) {
      const table = dict[this.lang] || dict.en;
      let str = table[key] !== undefined ? table[key] : dict.de[key] || key;
      if (vars) {
        Object.keys(vars).forEach((k) => {
          str = str.replace(new RegExp(`\\{${k}\\}`, "g"), vars[k]);
        });
      }
      return str;
    },

    applyDOM() {
      document.documentElement.lang = this.lang;
      document.querySelectorAll("[data-i18n]").forEach((el) => {
        el.textContent = this.t(el.getAttribute("data-i18n"));
      });
      document.querySelectorAll("[data-i18n-html]").forEach((el) => {
        el.innerHTML = this.t(el.getAttribute("data-i18n-html"));
      });
      document.querySelectorAll("[data-i18n-placeholder]").forEach((el) => {
        el.setAttribute("placeholder", this.t(el.getAttribute("data-i18n-placeholder")));
      });
      document.querySelectorAll("[data-i18n-title]").forEach((el) => {
        el.setAttribute("title", this.t(el.getAttribute("data-i18n-title")));
      });
      document.querySelectorAll(".lang-btn").forEach((b) => {
        b.classList.toggle("active", b.getAttribute("data-lang") === this.lang);
      });
    },

    setLang(newLang) {
      if (newLang !== "de" && newLang !== "en") return;
      this.lang = newLang;
      try {
        localStorage.setItem("piwinshrink_lang", newLang);
      } catch (_) {}
      this.applyDOM();
      this.listeners.forEach((fn) => fn(newLang));
    },

    onChange(fn) {
      this.listeners.push(fn);
    },
  };

  window.I18N = I18N;
})();
