(function () {
  const state = {
    view: "write",
    isAdmin: false,
    // Write tab
    writeSourceType: "catalog",
    catalogItems: [],
    selectedCatalogItem: null,
    writeLocalPath: "",
    writeLocalInsp: null,
    selectedWriteDrive: null,
    writeSpaceFits: true,
    // Shrink tab
    shrinkInputPath: "",
    shrinkInspection: null,
    shrinkComp: "",
    shrinkSpaceFits: true,
    // Backup tab
    selectedBackupDrive: null,
    backupComp: "zstd",
    backupSpaceFits: true,
    // Shared
    drives: [],
    cust: null,
    lastGeneratedKeyRelPath: "",
    lastOutputPath: "",
    // SSH Terminal tab
    sshHosts: [],
    selectedHostId: "",
    sshAuthType: "password",
    sshConnected: false,
    sshTargetLabel: "",
    term: null,
    fitAddon: null,
  };

  const $ = (id) => document.getElementById(id);
  const t = (key, vars) => (window.I18N ? window.I18N.t(key, vars) : key);

  function api() {
    return window.go && window.go.main && window.go.main.App ? window.go.main.App : null;
  }

  function fmtBytes(b) {
    if (!b || b <= 0) return "0 B";
    const u = ["B", "KiB", "MiB", "GiB", "TiB"];
    let i = 0;
    let v = b;
    while (v >= 1024 && i < u.length - 1) {
      v /= 1024;
      i++;
    }
    return `${v.toFixed(i > 1 ? 2 : 0)} ${u[i]}`;
  }

  function suggestShrunkPath(p) {
    if (!p) return "";
    let base = p.replace(/\.(gz|xz|zst|zstd)$/i, "").replace(/\.img$/i, "");
    return `${base}-shrunk.img`;
  }

  function formatSpaceSummary(res) {
    if (!res) return "";
    if (!window.I18N || window.I18N.lang === "de" || !res.availableBytes) {
      return res.summary || "";
    }
    const root = res.targetDriveRoot || "Disk";
    const free = fmtBytes(res.availableBytes);
    const req = fmtBytes(res.requiredPeakBytes);
    const est = res.estimatedFinalSize ? ` (est. final ~${fmtBytes(res.estimatedFinalSize)})` : "";
    if (res.fits) {
      return `Disk space on ${root} OK (required ~${req}${est}, free ${free}).`;
    }
    if (res.fitsInPlaceInstead) {
      return `Not enough space on ${root} for a copy (needs ${req}, free ${free}) — tip: enable 'Shrink In-Place'!`;
    }
    return `Insufficient space on ${root}: requires ${req}, available ${free}.`;
  }

  function applySpaceBanner(elId, res) {
    const el = $(elId);
    if (!el) return;
    if (!res) {
      el.className = "space-banner space-neutral";
      return;
    }
    el.classList.remove("hidden");
    el.textContent = formatSpaceSummary(res);
    if (res.fits) {
      el.className = "space-banner space-ok";
    } else if (res.fitsInPlaceInstead) {
      el.className = "space-banner space-hint";
    } else {
      el.className = "space-banner space-err";
    }
  }

  async function refreshWriteSpace() {
    const backend = api();
    if (!backend) return;

    const drv = state.drives.find((d) => d.number === state.selectedWriteDrive);
    const sdBytes = drv ? drv.sizeBytes : 0;

    if (state.writeSourceType === "catalog" && state.selectedCatalogItem) {
      const it = state.selectedCatalogItem;
      try {
        const sp = await backend.CheckWriteSpace(
          it.imageDownloadSize || 0,
          !!it.isCached,
          it.extractSize || 0,
          sdBytes
        );
        state.writeSpaceFits = sp ? sp.fits : true;
        applySpaceBanner("space-write", sp);
      } catch (_) {}
    } else if (state.writeSourceType === "local" && state.writeLocalPath) {
      const unp = state.writeLocalInsp
        ? state.writeLocalInsp.isCompressedInput
          ? Math.round(state.writeLocalInsp.fileSizeBytes * 3.0)
          : state.writeLocalInsp.fileSizeBytes
        : 0;
      try {
        const sp = await backend.CheckWriteSpace(0, true, unp, sdBytes);
        state.writeSpaceFits = sp ? sp.fits : true;
        applySpaceBanner("space-write", sp);
      } catch (_) {}
    } else {
      state.writeSpaceFits = true;
      $("space-write").className = "space-banner space-neutral";
      $("space-write").textContent = t("w_space_idle");
    }
    updateFooter();
  }

  async function refreshShrinkSpace() {
    const backend = api();
    if (!backend || !state.shrinkInputPath) {
      $("space-shrink").classList.add("hidden");
      state.shrinkSpaceFits = true;
      return;
    }
    try {
      const sp = await backend.CheckShrinkSpace(
        state.shrinkInputPath,
        $("txt-shrink-out").value.trim(),
        $("chk-shrink-inplace").checked,
        state.shrinkComp
      );
      state.shrinkSpaceFits = sp ? sp.fits : true;
      applySpaceBanner("space-shrink", sp);
    } catch (_) {}
    updateFooter();
  }

  async function refreshBackupSpace() {
    const backend = api();
    const outPath = $("txt-backup-out").value.trim();
    if (!backend || state.selectedBackupDrive === null || !outPath) {
      state.backupSpaceFits = true;
      $("space-backup").className = "space-banner space-neutral";
      $("space-backup").textContent = t("b_space_idle");
      return;
    }
    try {
      const sp = await backend.CheckBackupSpace(
        state.selectedBackupDrive,
        $("chk-backup-smart").checked,
        outPath,
        state.backupComp
      );
      state.backupSpaceFits = sp ? sp.fits : true;
      applySpaceBanner("space-backup", sp);
    } catch (_) {}
    updateFooter();
  }

  function collectCustFromForm() {
    return {
      enabled: $("cust-enabled").checked,
      initFormat: $("cust-initfmt").value,
      hostname: $("cust-hostname").value.trim(),
      username: $("cust-user").value.trim(),
      passwordPlain: $("cust-pass").value,
      passwordCrypt: state.cust ? state.cust.passwordCrypt || "" : "",
      passwordlessSudo: $("cust-sudo").checked,
      wifiConfigured: $("cust-wifi-on").checked,
      wifiSsid: $("cust-wifi-ssid").value.trim(),
      wifiPassword: $("cust-wifi-pass").value,
      wifiCountry: $("cust-wifi-cc").value,
      wifiHidden: $("cust-wifi-hidden").checked,
      sshEnabled: $("cust-ssh-on").checked,
      sshPasswordAuth: $("cust-ssh-pwauth").checked,
      sshAuthorizedKey: $("cust-ssh-key").value.trim(),
      timezone: $("cust-tz").value,
      keyboardLayout: $("cust-kb").value,
      enableI2C: $("cust-i2c").checked,
      enableSPI: $("cust-spi").checked,
      enable1Wire: $("cust-1wire").checked,
      enableSerial: $("cust-serial").checked,
    };
  }

  function populateCustForm(c) {
    if (!c) return;
    state.cust = c;
    $("cust-enabled").checked = !!c.enabled;
    $("chk-write-custom").checked = !!c.enabled;
    $("chk-shrink-custom").checked = !!c.enabled;
    $("cust-initfmt").value = c.initFormat || "auto";
    $("cust-hostname").value = c.hostname || "";
    $("cust-user").value = c.username || "pi";
    $("cust-pass").value = "";
    $("cust-pass-hint").textContent = c.passwordCrypt ? t("c_pass_saved") : "";
    $("cust-sudo").checked = c.passwordlessSudo !== false;
    $("cust-wifi-on").checked = !!c.wifiConfigured;
    $("cust-wifi-ssid").value = c.wifiSsid || "";
    $("cust-wifi-pass").value = c.wifiPassword || "";
    $("cust-wifi-cc").value = c.wifiCountry || "AT";
    $("cust-wifi-hidden").checked = !!c.wifiHidden;
    $("cust-ssh-on").checked = c.sshEnabled !== false;
    $("cust-ssh-pwauth").checked = c.sshPasswordAuth !== false;
    $("cust-ssh-key").value = c.sshAuthorizedKey || "";
    $("cust-tz").value = c.timezone || "Europe/Vienna";
    $("cust-kb").value = c.keyboardLayout || "de";
    $("cust-i2c").checked = !!c.enableI2C;
    $("cust-spi").checked = !!c.enableSPI;
    $("cust-1wire").checked = !!c.enable1Wire;
    $("cust-serial").checked = !!c.enableSerial;
    syncCustBadge();
  }

  function syncCustBadge() {
    const active = $("cust-enabled").checked;
    const badge = $("cust-badge");
    badge.textContent = active ? t("badge_on") : t("badge_off");
    badge.className = "flat-tag " + (active ? "tag-accent" : "tag-muted");
  }

  function syncSSHBadges() {
    $("ssh-state-dot").textContent = state.sshConnected ? t("badge_live") : t("badge_offline");
    $("ssh-state-dot").className = "flat-tag " + (state.sshConnected ? "tag-green" : "tag-muted");
    $("term-conn-badge").textContent = state.sshConnected ? t("t_badge_conn") : t("t_badge_disc");
    $("term-conn-badge").className = "flat-tag " + (state.sshConnected ? "tag-green" : "tag-muted");
    if (!state.sshConnected) {
      $("term-conn-title").textContent = t("t_title_disc");
    } else if (state.sshTargetLabel) {
      $("term-conn-title").textContent = state.sshTargetLabel;
    }
  }

  function switchView(view) {
    state.view = view;
    document.querySelectorAll(".nav-tab").forEach((b) => {
      b.classList.toggle("active", b.dataset.view === view);
    });
    ["write", "shrink", "backup", "customize", "terminal"].forEach((v) => {
      $(`view-${v}`).classList.toggle("hidden", v !== view);
    });
    $("admin-box-write").classList.toggle("hidden", state.isAdmin);
    $("admin-box-backup").classList.toggle("hidden", state.isAdmin);

    if (view === "write" || view === "backup") {
      refreshDrives();
    }
    if (view === "write" && state.catalogItems.length === 0) {
      loadOSCatalog();
    }
    if (view === "terminal") {
      ensureXtermInitialized();
      loadSSHHosts();
      setTimeout(() => {
        if (state.fitAddon) state.fitAddon.fit();
        if (state.term) state.term.focus();
      }, 40);
    }
    updateFooter();
  }

  function updateFooter() {
    const tag = $("status-mode-tag");
    const txt = $("status-text");
    const btn = $("btn-main-action");

    if (state.view === "terminal") {
      tag.textContent = "SSH TERMINAL";
      txt.textContent = state.sshConnected ? t("st_term_on") : t("st_term_off");
      btn.disabled = false;
      btn.textContent = state.sshConnected ? t("btn_term_disc") : t("btn_term_conn");
      return;
    }

    if (state.view === "customize") {
      tag.textContent = "CUSTOMISATION";
      txt.textContent = t("st_cust_info");
      btn.disabled = false;
      btn.textContent = t("btn_cust_save");
      return;
    }

    if (state.view === "write") {
      tag.textContent = "IMAGER";
      const hasSrc =
        (state.writeSourceType === "catalog" && state.selectedCatalogItem) ||
        (state.writeSourceType === "local" && state.writeLocalPath);
      if (!state.isAdmin) {
        btn.disabled = true;
        txt.textContent = t("st_write_admin");
        btn.textContent = t("btn_write_idle");
        return;
      }
      if (!hasSrc || state.selectedWriteDrive === null || !state.writeSpaceFits) {
        btn.disabled = true;
        txt.textContent = !state.writeSpaceFits ? t("st_write_nospace") : t("st_write_pick");
        btn.textContent = t("btn_write_idle");
        return;
      }
      const srcLabel =
        state.writeSourceType === "catalog"
          ? state.selectedCatalogItem.name
          : state.writeLocalPath.split(/[\\/]/).pop();
      btn.disabled = false;
      txt.textContent = t("st_write_ready", { src: srcLabel, drv: state.selectedWriteDrive });
      btn.textContent = t("btn_write_go");
      return;
    }

    if (state.view === "shrink") {
      tag.textContent = "PISHRINK";
      if (!state.shrinkInputPath || (state.shrinkInspection && !state.shrinkInspection.shrinkable) || !state.shrinkSpaceFits) {
        btn.disabled = true;
        txt.textContent = !state.shrinkSpaceFits ? t("st_shrink_nospace") : t("st_shrink_pick");
        btn.textContent = t("btn_shrink_idle");
        return;
      }
      btn.disabled = false;
      txt.textContent = t("st_shrink_ready", { file: state.shrinkInputPath.split(/[\\/]/).pop() });
      btn.textContent = state.shrinkComp
        ? t("btn_shrink_comp", { comp: state.shrinkComp.toUpperCase() })
        : t("btn_shrink_go");
      return;
    }

    if (state.view === "backup") {
      tag.textContent = "SD-BACKUP";
      if (!state.isAdmin) {
        btn.disabled = true;
        txt.textContent = t("st_backup_admin");
        btn.textContent = t("btn_backup_idle");
        return;
      }
      if (state.selectedBackupDrive === null || !$("txt-backup-out").value.trim() || !state.backupSpaceFits) {
        btn.disabled = true;
        txt.textContent = !state.backupSpaceFits ? t("st_backup_nospace") : t("st_backup_pick");
        btn.textContent = t("btn_backup_idle");
        return;
      }
      btn.disabled = false;
      txt.textContent = t("st_backup_ready", {
        drv: state.selectedBackupDrive,
        out: $("txt-backup-out").value.trim(),
      });
      btn.textContent = t("btn_backup_go");
    }
  }

  async function loadOSCatalog() {
    const backend = api();
    if (!backend) return;
    const box = $("os-list");
    box.innerHTML = `<div class="empty-state">${t("w_loading_cat")}</div>`;
    try {
      const items = await backend.FetchOSCatalog();
      state.catalogItems = items || [];
      if (state.catalogItems.length > 0 && !state.selectedCatalogItem) {
        state.selectedCatalogItem = state.catalogItems[0];
      }
      renderOSCatalog();
      refreshWriteSpace();
    } catch (err) {
      box.innerHTML = `<div class="empty-state">${t("d_cat_err")}${err}</div>`;
    }
    updateFooter();
  }

  function renderOSCatalog() {
    const box = $("os-list");
    if (!state.catalogItems.length) return;
    const q = $("os-search").value.trim().toLowerCase();
    const dev = $("os-device-filter").value.toLowerCase();

    const filtered = state.catalogItems.filter((it) => {
      if (q && !`${it.name} ${it.description} ${it.category}`.toLowerCase().includes(q)) {
        return false;
      }
      if (dev && it.devices && it.devices.length > 0) {
        const matchDev = it.devices.some((d) => d.toLowerCase().includes(dev));
        if (!matchDev) return false;
      }
      return true;
    });

    if (filtered.length === 0) {
      box.innerHTML = `<div class="empty-state">${t("d_cat_empty")}</div>`;
      return;
    }

    box.innerHTML = "";
    filtered.slice(0, 60).forEach((it) => {
      const el = document.createElement("div");
      const isSel = state.selectedCatalogItem && state.selectedCatalogItem.url === it.url;
      el.className = "list-tile-item" + (isSel ? " selected" : "");
      const fmtBadge = it.initFormat ? `<span class="flat-tag tag-muted">${it.initFormat}</span>` : "";
      const cacheBadge = it.isCached ? `<span class="flat-tag tag-green">${t("d_cached")}</span>` : "";
      el.innerHTML = `
        <div class="item-main">
          <strong>${it.name}</strong>
          <div class="item-sub">${it.description || it.category} &bull; ${it.releaseDate || ""}</div>
        </div>
        <div class="item-badges">
          ${cacheBadge}
          ${fmtBadge}
          <span class="flat-tag tag-dark">${fmtBytes(it.imageDownloadSize)}</span>
        </div>
      `;
      el.addEventListener("click", () => {
        state.selectedCatalogItem = it;
        renderOSCatalog();
        refreshWriteSpace();
      });
      box.appendChild(el);
    });
  }

  async function refreshDrives() {
    const backend = api();
    if (!backend) return;
    try {
      const drives = (await backend.ListRemovableDrives()) || [];
      state.drives = drives;
      renderDriveList("sd-list-write", "write");
      renderDriveList("sd-list-backup", "backup");
      refreshWriteSpace();
      refreshBackupSpace();
    } catch (err) {
      $("sd-list-write").innerHTML = `<div class="empty-state">Error: ${err}</div>`;
      $("sd-list-backup").innerHTML = `<div class="empty-state">Error: ${err}</div>`;
    }
    updateFooter();
  }

  function renderDriveList(containerId, targetKey) {
    const box = $(containerId);
    if (!state.drives.length) {
      box.innerHTML = `<div class="empty-state">${t("d_sd_none")}</div>`;
      if (targetKey === "write") state.selectedWriteDrive = null;
      else state.selectedBackupDrive = null;
      return;
    }

    if (targetKey === "write" && !state.drives.some((d) => d.number === state.selectedWriteDrive)) {
      state.selectedWriteDrive = state.drives[0].number;
    }
    if (targetKey === "backup" && !state.drives.some((d) => d.number === state.selectedBackupDrive)) {
      state.selectedBackupDrive = state.drives[0].number;
    }

    box.innerHTML = "";
    state.drives.forEach((d) => {
      const curSel = targetKey === "write" ? state.selectedWriteDrive : state.selectedBackupDrive;
      const div = document.createElement("div");
      div.className = "list-tile-item" + (curSel === d.number ? " selected" : "");
      const letters = d.driveLetters && d.driveLetters.length ? ` (${d.driveLetters.join(", ")})` : "";
      div.innerHTML = `
        <div class="item-main">
          <strong>${t("d_sd_drive")} #${d.number}: ${d.friendlyName}${letters}</strong>
          <div class="item-sub">${d.mediaType || "Removable Media"} &bull; ${d.busType}</div>
        </div>
        <span class="flat-tag tag-green">${fmtBytes(d.sizeBytes)}</span>
      `;
      div.addEventListener("click", () => {
        if (targetKey === "write") {
          state.selectedWriteDrive = d.number;
          refreshWriteSpace();
        } else {
          state.selectedBackupDrive = d.number;
          refreshBackupSpace();
        }
        renderDriveList(containerId, targetKey);
        updateFooter();
      });
      box.appendChild(div);
    });
  }

  function renderShrinkInspector() {
    const info = state.shrinkInspection;
    if (!info) return;
    $("shrink-inspector").classList.remove("hidden");
    $("insp-name").textContent = info.fileName;

    if (info.isCompressedInput) {
      $("insp-scheme").textContent = info.compressionFormat.toUpperCase();
      $("insp-save-tag").textContent = fmtBytes(info.fileSizeBytes);
      $("insp-warn").classList.add("hidden");
      $("insp-bars").classList.add("hidden");
      $("chk-shrink-inplace").checked = false;
      $("chk-shrink-inplace").disabled = true;
      $("shrink-out-row").classList.remove("hidden");
    } else if (!info.shrinkable) {
      $("insp-scheme").textContent = "ERROR";
      $("insp-save-tag").textContent = t("d_not_shrinkable");
      $("insp-warn").classList.remove("hidden");
      $("insp-warn").textContent = info.reasonIfNotShrinkable;
      $("insp-bars").classList.add("hidden");
    } else {
      $("chk-shrink-inplace").disabled = false;
      $("insp-warn").classList.add("hidden");
      $("insp-bars").classList.remove("hidden");
      $("insp-scheme").textContent = info.table.scheme;
      $("insp-save-tag").textContent = t("d_savings", { pct: info.estimatedSavedPercent.toFixed(1) });

      const tot = Math.max(info.fileSizeBytes, 1);
      const bootB = info.bootPartition ? info.bootPartition.sizeBytes : 0;
      const usedB = info.rootExt4 ? info.rootExt4.usedBytes : 0;
      const bPct = Math.max((bootB / tot) * 100, 3);
      const uPct = Math.max((usedB / tot) * 100, 5);
      $("bar-boot").style.width = `${bPct}%`;
      $("bar-used").style.width = `${uPct}%`;
      $("bar-free").style.width = `${Math.max(100 - bPct - uPct, 0)}%`;

      $("st-cur").textContent = fmtBytes(info.fileSizeBytes);
      $("st-used").textContent = fmtBytes(usedB);
      $("st-est").textContent = `~${fmtBytes(info.estimatedShrunkBytes)}`;
      $("st-uuid").textContent = info.rootPartition ? info.rootPartition.partUuid : "-";
    }
  }

  async function loadShrinkFile(p) {
    if (!p) return;
    state.shrinkInputPath = p;
    $("shrink-file-title").removeAttribute("data-i18n");
    $("shrink-file-sub").removeAttribute("data-i18n");
    $("shrink-file-title").textContent = p.split(/[\\/]/).pop();
    $("shrink-file-sub").textContent = p;
    if (!$("chk-shrink-inplace").checked) {
      $("txt-shrink-out").value = suggestShrunkPath(p);
    }

    const backend = api();
    if (!backend) return;
    try {
      const info = await backend.InspectImage(p);
      state.shrinkInspection = info;
      renderShrinkInspector();
    } catch (err) {
      $("shrink-inspector").classList.remove("hidden");
      $("insp-warn").classList.remove("hidden");
      $("insp-warn").textContent = String(err);
    }
    refreshShrinkSpace();
  }

  // ==================== SSH TERMINAL & HOST PROFILES ====================

  function ensureXtermInitialized() {
    if (state.term || !window.Terminal) return;
    const term = new window.Terminal({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: "Consolas, 'Cascadia Mono', monospace",
      theme: {
        background: "#0f172a",
        foreground: "#f1f5f9",
        cursor: "#d91b5c",
      },
    });
    const fitAddon = window.FitAddon ? new window.FitAddon.FitAddon() : null;
    if (fitAddon) term.loadAddon(fitAddon);

    const container = $("xterm-container");
    term.open(container);
    if (fitAddon) fitAddon.fit();

    term.writeln(`\x1b[1;35m${t("d_term_welcome")}\x1b[0m`);
    term.writeln("");

    term.onData((data) => {
      if (state.sshConnected && api()) {
        api().SendSSHInput(data);
      }
    });

    if (window.ResizeObserver && fitAddon) {
      const ro = new ResizeObserver(() => {
        if (state.view === "terminal") {
          fitAddon.fit();
          if (state.sshConnected && api()) {
            api().ResizeSSHTerminal(term.cols, term.rows);
          }
        }
      });
      ro.observe(container);
    }

    state.term = term;
    state.fitAddon = fitAddon;
  }

  function setSSHAuthMode(mode) {
    state.sshAuthType = mode === "key" ? "key" : "password";
    $("ssh-auth-pw").classList.toggle("active", state.sshAuthType === "password");
    $("ssh-auth-key").classList.toggle("active", state.sshAuthType === "key");
    $("ssh-pw-block").classList.toggle("hidden", state.sshAuthType !== "password");
    $("ssh-key-block").classList.toggle("hidden", state.sshAuthType !== "key");
  }

  function fillHostEditor(h) {
    if (!h) {
      state.selectedHostId = "";
      $("ssh-id").value = "";
      $("ssh-name").value = "";
      $("ssh-host").value = "";
      $("ssh-port").value = "22";
      $("ssh-user").value = "pi";
      $("ssh-pass").value = "";
      $("ssh-keypath").value = "";
      setSSHAuthMode("password");
      $("btn-host-delete").classList.add("hidden");
      renderSSHHostList();
      return;
    }
    state.selectedHostId = h.id;
    $("ssh-id").value = h.id || "";
    $("ssh-name").value = h.name || "";
    $("ssh-host").value = h.host || "";
    $("ssh-port").value = String(h.port || 22);
    $("ssh-user").value = h.username || "pi";
    $("ssh-pass").value = h.password || "";
    $("ssh-keypath").value = h.privateKeyPath || "";
    setSSHAuthMode(h.authType || "password");
    $("btn-host-delete").classList.toggle("hidden", !h.id);
    renderSSHHostList();
  }

  function collectHostEditor() {
    return {
      id: $("ssh-id").value.trim(),
      name: $("ssh-name").value.trim(),
      host: $("ssh-host").value.trim(),
      port: parseInt($("ssh-port").value, 10) || 22,
      username: $("ssh-user").value.trim() || "pi",
      authType: state.sshAuthType,
      password: $("ssh-pass").value,
      privateKeyPath: $("ssh-keypath").value.trim(),
    };
  }

  async function loadSSHHosts() {
    const backend = api();
    if (!backend) return;
    try {
      const list = (await backend.ListSSHHosts()) || [];
      state.sshHosts = list;
      renderSSHHostList();
      if (list.length > 0 && !state.selectedHostId) {
        fillHostEditor(list[0]);
      }
    } catch (_) {}
  }

  function renderSSHHostList() {
    const box = $("ssh-host-list");
    if (!state.sshHosts.length) {
      box.innerHTML = `<div class="empty-state">${t("t_hosts_empty")}</div>`;
      return;
    }
    box.innerHTML = "";
    state.sshHosts.forEach((h) => {
      const div = document.createElement("div");
      div.className = "list-tile-item" + (state.selectedHostId === h.id ? " selected" : "");
      const authLabel = h.authType === "key" ? t("d_auth_key_tag") : t("d_auth_pw_tag");
      div.innerHTML = `
        <div class="item-main">
          <strong>${h.name}</strong>
          <div class="item-sub">${h.username}@${h.host}:${h.port || 22}</div>
        </div>
        <span class="flat-tag tag-muted">${authLabel}</span>
      `;
      div.addEventListener("click", () => fillHostEditor(h));
      div.addEventListener("dblclick", () => {
        fillHostEditor(h);
        connectSSHFromEditor();
      });
      box.appendChild(div);
    });
  }

  async function saveHostFromEditor() {
    const backend = api();
    if (!backend) return null;
    try {
      const prof = collectHostEditor();
      const all = await backend.SaveSSHHost(prof);
      state.sshHosts = all || [];
      const saved = state.sshHosts.find((x) => x.host === prof.host && x.username === prof.username) || state.sshHosts[state.sshHosts.length - 1];
      if (saved) fillHostEditor(saved);
      return saved;
    } catch (err) {
      if (state.term) state.term.writeln(`\r\n\x1b[31mError: ${err}\x1b[0m`);
      return null;
    }
  }

  async function connectSSHFromEditor() {
    const backend = api();
    if (!backend) return;
    ensureXtermInitialized();
    const prof = collectHostEditor();
    if (!prof.host) {
      state.term.writeln(`\r\n\x1b[33m${t("d_term_need_host")}\x1b[0m`);
      return;
    }
    state.term.writeln(`\r\n${t("d_term_connecting")} \x1b[1m${prof.username}@${prof.host}:${prof.port}\x1b[0m ...`);
    try {
      if (state.fitAddon) state.fitAddon.fit();
      await backend.ConnectSSH(prof, state.term.cols || 100, state.term.rows || 28);
      state.term.focus();
    } catch (err) {
      state.term.writeln(`\x1b[31m${t("d_term_conn_err")}: ${err}\x1b[0m`);
    }
  }

  // ==================== ACTIONS & JOBS ====================

  function showRunningUI(initialMsg) {
    $("log-pre").textContent = "";
    $("btn-toggle-log").classList.remove("hidden");
    $("footer-idle").classList.add("hidden");
    $("footer-done").classList.add("hidden");
    $("footer-running").classList.remove("hidden");
    $("prog-bar").style.width = "1%";
    $("prog-pct").textContent = "1%";
    $("prog-msg").textContent = initialMsg;
  }

  async function triggerMainAction() {
    const backend = api();
    if (!backend) return;

    if (state.view === "terminal") {
      if (state.sshConnected) {
        await backend.DisconnectSSH();
      } else {
        await connectSSHFromEditor();
      }
      return;
    }

    if (state.view === "customize") {
      await saveCustProfile();
      return;
    }

    const custCfg = collectCustFromForm();

    if (state.view === "write") {
      showRunningUI(t("run_write"));
      try {
        await backend.StartWriteJob({
          sourceType: state.writeSourceType,
          localPath: state.writeLocalPath,
          catalogItem: state.selectedCatalogItem,
          driveNumber: state.selectedWriteDrive,
          verifyAfterWrite: $("chk-write-verify").checked,
          applyCustom: $("chk-write-custom").checked,
          customisation: custCfg,
        });
      } catch (err) {
        handleJobError(String(err));
      }
      return;
    }

    if (state.view === "shrink") {
      showRunningUI(t("run_shrink"));
      try {
        await backend.StartJob({
          mode: "file",
          inputPath: state.shrinkInputPath,
          outputPath: $("txt-shrink-out").value.trim(),
          inPlace: $("chk-shrink-inplace").checked,
          autoExpand: $("chk-shrink-autoexpand").checked,
          cleanLogsAndCache: $("chk-shrink-clean").checked,
          anonymizeImage: $("chk-shrink-anon").checked,
          advancedRepair: $("chk-shrink-repair").checked,
          zeroFreeSpace: $("chk-shrink-zerofree").checked,
          applyCustom: $("chk-shrink-custom").checked,
          customisation: custCfg,
          compression: state.shrinkComp,
          keepUncompressed: $("chk-shrink-keep").checked,
        });
      } catch (err) {
        handleJobError(String(err));
      }
      return;
    }

    if (state.view === "backup") {
      showRunningUI(t("run_backup"));
      try {
        await backend.StartJob({
          mode: "sdcard",
          driveNumber: state.selectedBackupDrive,
          smartRead: $("chk-backup-smart").checked,
          outputPath: $("txt-backup-out").value.trim(),
          inPlace: true,
          autoExpand: $("chk-backup-autoexpand").checked,
          cleanLogsAndCache: $("chk-backup-clean").checked,
          zeroFreeSpace: $("chk-backup-zerofree").checked,
          compression: state.backupComp,
          keepUncompressed: false,
        });
      } catch (err) {
        handleJobError(String(err));
      }
    }
  }

  function handleJobError(msg) {
    $("log-pre").textContent += "ERROR: " + msg + "\n";
    $("footer-running").classList.add("hidden");
    $("footer-idle").classList.remove("hidden");
    $("status-text").textContent = msg;
    $("log-drawer").classList.remove("hidden");
  }

  async function saveCustProfile() {
    const backend = api();
    if (!backend) return;
    const rawForm = collectCustFromForm();
    const plainPw = rawForm.passwordPlain;
    const saved = await backend.SaveCustomisation(rawForm);
    populateCustForm(saved);

    if ($("cust-sync-sshhost").checked && rawForm.hostname) {
      const hostFqdn = rawForm.hostname.includes(".") ? rawForm.hostname : `${rawForm.hostname}.local`;
      const useKey = !!state.lastGeneratedKeyRelPath || (!!rawForm.sshAuthorizedKey && !rawForm.sshPasswordAuth);
      const existing = state.sshHosts.find((h) => h.host === hostFqdn);
      await backend.SaveSSHHost({
        id: existing ? existing.id : "",
        name: rawForm.hostname,
        host: hostFqdn,
        port: 22,
        username: rawForm.username || "pi",
        authType: useKey && state.lastGeneratedKeyRelPath ? "key" : "password",
        password: plainPw || (existing ? existing.password : ""),
        privateKeyPath: state.lastGeneratedKeyRelPath || (existing ? existing.privateKeyPath : ""),
      });
      await loadSSHHosts();
    }

    $("cust-save-msg").textContent = t("c_saved_msg");
    $("cust-save-msg").classList.remove("hidden");
    setTimeout(() => $("cust-save-msg").classList.add("hidden"), 2600);
  }

  function init() {
    if (window.I18N) {
      window.I18N.applyDOM();
      document.querySelectorAll(".lang-btn").forEach((b) => {
        b.addEventListener("click", () => window.I18N.setLang(b.getAttribute("data-lang")));
      });
      window.I18N.onChange(() => {
        syncCustBadge();
        syncSSHBadges();
        if (state.cust) {
          $("cust-pass-hint").textContent = state.cust.passwordCrypt ? t("c_pass_saved") : "";
        }
        renderOSCatalog();
        renderDriveList("sd-list-write", "write");
        renderDriveList("sd-list-backup", "backup");
        renderShrinkInspector();
        renderSSHHostList();
        refreshWriteSpace();
        refreshShrinkSpace();
        refreshBackupSpace();
        updateFooter();
      });
    }

    document.querySelectorAll(".nav-tab").forEach((b) => {
      b.addEventListener("click", () => switchView(b.dataset.view));
    });

    $("src-btn-catalog").addEventListener("click", () => {
      state.writeSourceType = "catalog";
      $("src-btn-catalog").classList.add("active");
      $("src-btn-local").classList.remove("active");
      $("write-catalog-box").classList.remove("hidden");
      $("write-local-box").classList.add("hidden");
      refreshWriteSpace();
    });

    $("src-btn-local").addEventListener("click", () => {
      state.writeSourceType = "local";
      $("src-btn-local").classList.add("active");
      $("src-btn-catalog").classList.remove("active");
      $("write-local-box").classList.remove("hidden");
      $("write-catalog-box").classList.add("hidden");
      refreshWriteSpace();
    });

    $("os-search").addEventListener("input", renderOSCatalog);
    $("os-device-filter").addEventListener("change", renderOSCatalog);
    $("btn-reload-os").addEventListener("click", loadOSCatalog);

    const pickWriteLocal = async (e) => {
      if (e) e.stopPropagation();
      if (!api()) return;
      const chosen = await api().SelectInputImage();
      if (chosen) {
        state.writeLocalPath = chosen;
        $("write-file-title").removeAttribute("data-i18n");
        $("write-file-sub").removeAttribute("data-i18n");
        $("write-file-title").textContent = chosen.split(/[\\/]/).pop();
        $("write-file-sub").textContent = chosen;
        try {
          state.writeLocalInsp = await api().InspectImage(chosen);
        } catch (_) {}
        refreshWriteSpace();
      }
    };
    $("write-dropzone").addEventListener("click", pickWriteLocal);
    $("btn-write-browse").addEventListener("click", pickWriteLocal);

    const pickShrinkIn = async (e) => {
      if (e) e.stopPropagation();
      if (!api()) return;
      const chosen = await api().SelectInputImage();
      if (chosen) loadShrinkFile(chosen);
    };
    $("shrink-dropzone").addEventListener("click", pickShrinkIn);
    $("btn-shrink-browse").addEventListener("click", pickShrinkIn);

    $("btn-shrink-out").addEventListener("click", async () => {
      if (!api()) return;
      const chosen = await api().SelectOutputImage($("txt-shrink-out").value);
      if (chosen) {
        $("txt-shrink-out").value = chosen;
        refreshShrinkSpace();
      }
    });
    $("txt-shrink-out").addEventListener("change", refreshShrinkSpace);

    $("btn-backup-out").addEventListener("click", async () => {
      if (!api()) return;
      const chosen = await api().SelectOutputImage($("txt-backup-out").value);
      if (chosen) {
        $("txt-backup-out").value = chosen;
        refreshBackupSpace();
      }
    });
    $("txt-backup-out").addEventListener("change", refreshBackupSpace);
    $("chk-backup-smart").addEventListener("change", refreshBackupSpace);

    $("chk-shrink-inplace").addEventListener("change", (e) => {
      $("shrink-out-row").classList.toggle("hidden", e.target.checked);
      refreshShrinkSpace();
    });

    document.querySelectorAll("#shrink-comp-pills .pill-btn").forEach((b) => {
      b.addEventListener("click", () => {
        document.querySelectorAll("#shrink-comp-pills .pill-btn").forEach((x) => x.classList.remove("active"));
        b.classList.add("active");
        state.shrinkComp = b.dataset.comp || "";
        $("row-shrink-keep").classList.toggle("hidden", state.shrinkComp === "");
        refreshShrinkSpace();
      });
    });

    document.querySelectorAll("#backup-comp-pills .pill-btn").forEach((b) => {
      b.addEventListener("click", () => {
        document.querySelectorAll("#backup-comp-pills .pill-btn").forEach((x) => x.classList.remove("active"));
        b.classList.add("active");
        state.backupComp = b.dataset.bcomp || "";
        refreshBackupSpace();
      });
    });

    $("btn-refresh-sd-write").addEventListener("click", refreshDrives);
    $("btn-refresh-sd-backup").addEventListener("click", refreshDrives);

    document.querySelectorAll(".btn-elevate-any").forEach((b) => {
      b.addEventListener("click", () => api() && api().RelaunchAsAdmin());
    });

    $("btn-jump-cust-1").addEventListener("click", () => switchView("customize"));
    $("cust-enabled").addEventListener("change", (e) => {
      $("chk-write-custom").checked = e.target.checked;
      $("chk-shrink-custom").checked = e.target.checked;
      syncCustBadge();
    });
    $("chk-write-custom").addEventListener("change", (e) => {
      $("cust-enabled").checked = e.target.checked;
      syncCustBadge();
    });
    $("chk-shrink-custom").addEventListener("change", (e) => {
      $("cust-enabled").checked = e.target.checked;
      syncCustBadge();
    });

    $("btn-gen-sshkey-cust").addEventListener("click", async () => {
      if (!api()) return;
      const lbl = $("cust-hostname").value.trim() || "raspberrypi";
      try {
        const kp = await api().GenerateSSHKeyPair(lbl);
        $("cust-ssh-key").value = kp.publicKeyLine;
        $("cust-ssh-on").checked = true;
        $("cust-enabled").checked = true;
        syncCustBadge();
        state.lastGeneratedKeyRelPath = kp.privateKeyRelPath;
        const infoEl = $("cust-keygen-info");
        infoEl.textContent = t("d_keygen_ok", { path: kp.privateKeyRelPath });
        infoEl.classList.remove("hidden");
      } catch (err) {
        alert("SSH Key generation failed: " + err);
      }
    });

    $("btn-load-pubkey").addEventListener("click", async () => {
      if (!api()) return;
      const key = await api().SelectSSHPubKeyFile();
      if (key) $("cust-ssh-key").value = key;
    });

    $("btn-save-cust").addEventListener("click", saveCustProfile);

    $("btn-host-new").addEventListener("click", () => fillHostEditor(null));
    $("ssh-auth-pw").addEventListener("click", () => setSSHAuthMode("password"));
    $("ssh-auth-key").addEventListener("click", () => setSSHAuthMode("key"));

    $("btn-browse-privkey").addEventListener("click", async () => {
      if (!api()) return;
      const p = await api().SelectSSHPrivateKeyFile();
      if (p) $("ssh-keypath").value = p;
    });

    $("btn-gen-sshkey-term").addEventListener("click", async () => {
      if (!api()) return;
      const lbl = $("ssh-name").value.trim() || $("ssh-host").value.trim() || "pi";
      try {
        const kp = await api().GenerateSSHKeyPair(lbl);
        $("ssh-keypath").value = kp.privateKeyRelPath;
        $("cust-ssh-key").value = kp.publicKeyLine;
        state.lastGeneratedKeyRelPath = kp.privateKeyRelPath;
        if (state.term) {
          state.term.writeln(`\r\n\x1b[32m${t("d_keygen_term1")}\x1b[0m ${kp.privateKeyRelPath}`);
          state.term.writeln(t("d_keygen_term2"));
        }
      } catch (err) {
        if (state.term) state.term.writeln(`\r\n\x1b[31mError: ${err}\x1b[0m`);
      }
    });

    $("btn-host-save").addEventListener("click", saveHostFromEditor);
    $("btn-host-delete").addEventListener("click", async () => {
      const id = $("ssh-id").value.trim();
      if (!id || !api()) return;
      const rest = await api().DeleteSSHHost(id);
      state.sshHosts = rest || [];
      fillHostEditor(state.sshHosts[0] || null);
    });
    $("btn-host-connect").addEventListener("click", async () => {
      await saveHostFromEditor();
      await connectSSHFromEditor();
    });

    $("btn-term-clear").addEventListener("click", () => state.term && state.term.clear());
    $("btn-term-disconnect").addEventListener("click", () => api() && api().DisconnectSSH());

    $("btn-main-action").addEventListener("click", triggerMainAction);
    $("btn-cancel-job").addEventListener("click", () => api() && api().CancelJob());

    $("btn-toggle-log").addEventListener("click", () => $("log-drawer").classList.toggle("hidden"));
    $("btn-show-log-run").addEventListener("click", () => $("log-drawer").classList.toggle("hidden"));
    $("btn-close-log").addEventListener("click", () => $("log-drawer").classList.add("hidden"));

    $("btn-done-reset").addEventListener("click", () => {
      $("footer-done").classList.add("hidden");
      $("footer-idle").classList.remove("hidden");
      updateFooter();
    });
    $("btn-done-explorer").addEventListener("click", () => {
      if (api() && state.lastOutputPath) api().RevealInExplorer(state.lastOutputPath);
    });

    syncCustBadge();
    syncSSHBadges();
    updateFooter();

    const connectWails = async () => {
      if (!window.runtime || !api()) {
        setTimeout(connectWails, 60);
        return;
      }

      const st = await api().GetStatus();
      state.isAdmin = st.isAdmin;
      $("admin-box-write").classList.toggle("hidden", state.isAdmin);
      $("admin-box-backup").classList.toggle("hidden", state.isAdmin);
      if (st.hostsFilePath) {
        $("hosts-file-label").textContent = st.hostsFilePath;
        $("hosts-file-label").title = st.hostsFilePath;
      }

      const savedCust = await api().GetCustomisation();
      populateCustForm(savedCust);

      await loadSSHHosts();
      refreshDrives();
      loadOSCatalog();

      window.runtime.EventsOn("file:dropped", async (p) => {
        if (state.view === "write") {
          $("src-btn-local").click();
          state.writeLocalPath = p;
          $("write-file-title").removeAttribute("data-i18n");
          $("write-file-sub").removeAttribute("data-i18n");
          $("write-file-title").textContent = p.split(/[\\/]/).pop();
          $("write-file-sub").textContent = p;
          try {
            state.writeLocalInsp = await api().InspectImage(p);
          } catch (_) {}
          refreshWriteSpace();
        } else {
          switchView("shrink");
          loadShrinkFile(p);
        }
      });

      window.runtime.EventsOn("ssh:data", (chunk) => {
        if (state.term) state.term.write(chunk);
      });

      window.runtime.EventsOn("ssh:connected", (target) => {
        state.sshConnected = true;
        state.sshTargetLabel = target;
        syncSSHBadges();
        $("btn-term-disconnect").classList.remove("hidden");
        updateFooter();
      });

      window.runtime.EventsOn("ssh:disconnected", (reason) => {
        state.sshConnected = false;
        state.sshTargetLabel = "";
        syncSSHBadges();
        $("btn-term-disconnect").classList.add("hidden");
        if (state.term) {
          state.term.writeln(`\r\n\x1b[33m--- ${reason || "Disconnected"} ---\x1b[0m`);
        }
        updateFooter();
      });

      window.runtime.EventsOn("job:progress", (ev) => {
        $("prog-step").textContent = `${ev.stepNumber}/${ev.totalSteps}`;
        $("prog-msg").textContent = ev.message;
        const pct = Math.min(Math.max(ev.percent || 0, 0), 100);
        $("prog-bar").style.width = `${pct.toFixed(1)}%`;
        $("prog-pct").textContent = `${pct.toFixed(0)}%`;
        if (ev.speedMbps && ev.speedMbps > 0.1) {
          $("prog-speed").classList.remove("hidden");
          $("prog-speed").textContent = `${ev.speedMbps.toFixed(1)} MB/s`;
        } else {
          $("prog-speed").classList.add("hidden");
        }
      });

      window.runtime.EventsOn("job:log", (line) => {
        const pre = $("log-pre");
        pre.textContent += line + "\n";
        pre.scrollTop = pre.scrollHeight;
      });

      window.runtime.EventsOn("job:completed", (res) => {
        state.lastOutputPath = res.finalOutputPath || "";
        $("footer-running").classList.add("hidden");
        $("footer-done").classList.remove("hidden");
        $("done-title").textContent = res.title || t("f_done_title");
        $("done-summary").textContent = res.summary || "";
        $("btn-done-explorer").classList.toggle("hidden", !state.lastOutputPath);
        if (state.view === "write") loadOSCatalog();
      });

      window.runtime.EventsOn("job:error", (msg) => handleJobError(msg));
      window.runtime.EventsOn("job:canceled", (msg) => {
        $("footer-running").classList.add("hidden");
        $("footer-idle").classList.remove("hidden");
        $("status-text").textContent = msg;
      });
    };

    connectWails();
  }

  document.addEventListener("DOMContentLoaded", init);
})();
