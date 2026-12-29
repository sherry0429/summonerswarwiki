(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);
  const authToken =
    document.querySelector('meta[name="sw-token"]')?.getAttribute("content") || "";
  const authHeaders = authToken ? { "X-Auth-Token": authToken } : {};
  const PLACEHOLDER = "static/placeholder.svg";

  const state = {
    lookups: null,
    monsters: [],
    allMonsters: [],
    monsterTotal: 0,
    monsterLimit: 30,
    monsterOffset: 0,
    monsterQuery: "",
    selectedId: null,
    editing: null,
    isNew: false,
    tagEditing: null,
    familyEditing: null,
    iconFile: null,
  };

  const esc = (value) =>
    String(value == null ? "" : value)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");

  const apiUrl = (path) => new URL(path, window.location.href).toString();

  async function api(path, options = {}) {
    const headers = { ...(options.headers || {}), ...authHeaders };
    const response = await fetch(apiUrl(path), { ...options, headers });
    const text = await response.text();
    let data = {};
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (err) {
        throw new Error(`响应不是 JSON（HTTP ${response.status}）`);
      }
    }
    if (!response.ok || data.ok === false) {
      throw new Error(data.error || `请求失败（HTTP ${response.status}）`);
    }
    return data;
  }

  const jsonApi = (path, method, payload) =>
    api(path, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });

  let noticeTimer = null;
  function notice(message, kind = "info") {
    const el = $("admin-notice");
    if (!el) return;
    el.textContent = message;
    el.className = `message ${kind}`;
    el.classList.remove("hidden");
    clearTimeout(noticeTimer);
    if (kind !== "error") {
      noticeTimer = setTimeout(() => el.classList.add("hidden"), 5000);
    }
  }

  function reportError(err) {
    notice(err && err.message ? err.message : String(err), "error");
  }

  function run(task) {
    Promise.resolve()
      .then(task)
      .catch(reportError);
  }

  function value(id) {
    const el = $(id);
    return el ? el.value.trim() : "";
  }

  function setValue(id, val) {
    const el = $(id);
    if (el) el.value = val == null ? "" : String(val);
  }

  function parseIntField(text, label, { optional = true } = {}) {
    const trimmed = String(text == null ? "" : text).trim();
    if (trimmed === "") {
      if (optional) return null;
      throw new Error(`${label} 不能为空`);
    }
    if (!/^-?\d+$/.test(trimmed)) {
      throw new Error(`${label} 必须是整数`);
    }
    const number = Number(trimmed);
    if (!Number.isSafeInteger(number)) {
      throw new Error(`${label} 超出整数范围`);
    }
    return number;
  }

  function parseFloatField(text, label) {
    const trimmed = String(text == null ? "" : text).trim();
    if (trimmed === "") return null;
    const number = Number(trimmed);
    if (!Number.isFinite(number)) {
      throw new Error(`${label} 必须是数字`);
    }
    return number;
  }

  function nullableText(id) {
    const text = value(id);
    return text === "" ? null : text;
  }

  function optionalIntValue(text, label) {
    return parseIntField(text, label, { optional: true });
  }

  // ------------------------------------------------------------------
  // Tabs and lookup rendering
  // ------------------------------------------------------------------

  function activateTab(name) {
    document.querySelectorAll(".admin-tab").forEach((button) => {
      const active = button.dataset.tab === name;
      button.classList.toggle("active", active);
      button.setAttribute("aria-selected", active ? "true" : "false");
    });
    ["monsters", "tags", "families"].forEach((tab) => {
      $("tab-" + tab)?.classList.toggle("hidden", tab !== name);
    });
  }

  function updateMeta() {
    const counts = state.lookups?.counts || {};
    const parts = [];
    if (counts.monster_profiles != null) parts.push(`魔灵 ${counts.monster_profiles}`);
    if (counts.monster_assets != null) parts.push(`图标 ${counts.monster_assets}`);
    if (counts.tags != null) parts.push(`标签 ${counts.tags}`);
    const meta = $("admin-meta");
    if (meta) meta.textContent = parts.join(" · ");
  }

  function renderElementOptions() {
    const select = $("monster-element");
    if (!select) return;
    const current = select.value;
    select.innerHTML = '<option value="">选择元素</option>';
    for (const element of state.lookups?.elements || []) {
      const option = document.createElement("option");
      option.value = element.key;
      option.textContent = `${element.name} (${element.key})`;
      select.append(option);
    }
    if (current) select.value = current;
  }

  function renderFamilyOptions() {
    const select = $("monster-family");
    if (!select) return;
    const current = select.value;
    select.innerHTML = '<option value="">无家族</option>';
    for (const family of state.lookups?.families || []) {
      const option = document.createElement("option");
      option.value = String(family.id);
      option.textContent =
        family.external_id == null
          ? family.name
          : `${family.name} (#${family.external_id})`;
      select.append(option);
    }
    if (current) {
      select.value = current;
      if (select.value !== current) select.value = "";
    }
  }

  function checkedTagKeys() {
    return Array.from(
      document.querySelectorAll('#monster-tags input[type="checkbox"]:checked')
    ).map((input) => input.value);
  }

  function renderTagCheckboxes(selected = []) {
    const container = $("monster-tags");
    if (!container) return;
    const chosen = new Set(selected);
    container.innerHTML = "";
    const tags = [...(state.lookups?.tags || [])];
    tags.sort((a, b) => (a.sort_order || 0) - (b.sort_order || 0) || a.key.localeCompare(b.key));
    for (const tag of tags) {
      const label = document.createElement("label");
      label.className = "tag-check";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.value = tag.key;
      input.checked = chosen.has(tag.key);
      const text = document.createElement("span");
      text.textContent = `${tag.label}`;
      text.title = tag.key;
      label.append(input, text);
      container.append(label);
    }
    if (!tags.length) {
      container.innerHTML = '<span class="muted">暂无标签</span>';
    }
  }

  function renderTagTable() {
    const body = $("tag-list");
    if (!body) return;
    body.innerHTML = "";
    const tags = state.lookups?.tags || [];
    if (!tags.length) {
      body.innerHTML = '<tr><td colspan="5" class="table-empty">暂无标签</td></tr>';
      return;
    }
    for (const tag of tags) {
      const row = document.createElement("tr");
      row.innerHTML = `
        <td><code>${esc(tag.key)}</code></td>
        <td>${esc(tag.label)}</td>
        <td>${esc(tag.category || "—")}</td>
        <td>${esc(tag.monster_count)}</td>
        <td>
          <div class="cell-actions">
            <button class="ghost-button" type="button" data-tag-action="edit" data-key="${esc(tag.key)}">编辑</button>
            <button class="ghost-button danger" type="button" data-tag-action="delete" data-key="${esc(tag.key)}">删除</button>
          </div>
        </td>`;
      body.append(row);
    }
  }

  function renderFamilyTable() {
    const body = $("family-list");
    if (!body) return;
    body.innerHTML = "";
    const families = state.lookups?.families || [];
    if (!families.length) {
      body.innerHTML = '<tr><td colspan="5" class="table-empty">暂无家族</td></tr>';
      return;
    }
    for (const family of families) {
      const row = document.createElement("tr");
      row.innerHTML = `
        <td>${esc(family.id)}</td>
        <td>${esc(family.name)}</td>
        <td>${esc(family.external_id == null ? "—" : family.external_id)}</td>
        <td>${esc(family.monster_count)}</td>
        <td>
          <div class="cell-actions">
            <button class="ghost-button" type="button" data-family-action="edit" data-id="${esc(family.id)}">编辑</button>
            <button class="ghost-button danger" type="button" data-family-action="delete" data-id="${esc(family.id)}">删除</button>
          </div>
        </td>`;
      body.append(row);
    }
  }

  async function refreshLookups() {
    const data = await api("api/admin/lookups");
    state.lookups = data;
    renderElementOptions();
    renderFamilyOptions();
    renderTagCheckboxes(checkedTagKeys());
    renderTagTable();
    renderFamilyTable();
    updateMeta();
  }

  async function loadAllMonsterOptions() {
    const data = await api("api/admin/monsters?limit=5000");
    state.allMonsters = data.monsters || [];
    const datalist = $("monster-options");
    if (!datalist) return;
    datalist.innerHTML = "";
    const fragment = document.createDocumentFragment();
    for (const monster of state.allMonsters) {
      const option = document.createElement("option");
      option.value = String(monster.id);
      option.label = `${monster.name} · ${monster.element_name || monster.element || ""}`;
      option.textContent = option.label;
      fragment.append(option);
    }
    datalist.append(fragment);
  }

  // ------------------------------------------------------------------
  // Monster browser
  // ------------------------------------------------------------------

  function renderMonsterList() {
    const container = $("monster-list");
    if (!container) return;
    container.innerHTML = "";
    if (!state.monsters.length) {
      container.innerHTML = '<div class="table-empty">没有匹配的魔灵</div>';
    }
    for (const monster of state.monsters) {
      const row = document.createElement("button");
      row.type = "button";
      row.className = "monster-row";
      row.dataset.monsterId = String(monster.id);
      if (state.selectedId === monster.id) row.classList.add("active");
      const image = document.createElement("img");
      image.className = "monster-thumb";
      image.loading = "lazy";
      image.alt = monster.name;
      image.src = monster.icon_url || PLACEHOLDER;
      image.addEventListener("error", () => {
        image.src = PLACEHOLDER;
      }, { once: true });
      const copy = document.createElement("span");
      copy.className = "monster-row-copy";
      const strong = document.createElement("strong");
      strong.textContent = `${monster.name} · #${monster.id}`;
      const small = document.createElement("small");
      const labels = [
        monster.element_name || monster.element || "",
        monster.family_name || "",
        monster.has_stats ? "有统计" : "无统计",
        monster.has_icon ? "" : "无图标",
      ].filter(Boolean);
      small.textContent = labels.join(" · ");
      copy.append(strong, small);
      row.append(image, copy);
      row.addEventListener("click", () => run(() => selectMonster(monster.id)));
      container.append(row);
    }
    const page = Math.floor(state.monsterOffset / state.monsterLimit) + 1;
    const pages = Math.max(1, Math.ceil(state.monsterTotal / state.monsterLimit));
    $("monster-page-info").textContent = `第 ${page} / ${pages} 页 · 共 ${state.monsterTotal} 条`;
    $("monster-prev").disabled = state.monsterOffset <= 0;
    $("monster-next").disabled = state.monsterOffset + state.monsterLimit >= state.monsterTotal;
  }

  async function loadMonsterList() {
    const params = new URLSearchParams({
      limit: String(state.monsterLimit),
      offset: String(state.monsterOffset),
    });
    if (state.monsterQuery) params.set("q", state.monsterQuery);
    const data = await api(`api/admin/monsters?${params.toString()}`);
    state.monsters = data.monsters || [];
    state.monsterTotal = Number(data.total || 0);
    state.monsterLimit = Number(data.limit || state.monsterLimit);
    state.monsterOffset = Number(data.offset || 0);
    renderMonsterList();
  }

  // ------------------------------------------------------------------
  // Monster editor
  // ------------------------------------------------------------------

  function setMonsterTitle(title, subtitle) {
    $("editor-title").textContent = title;
    $("editor-subtitle").textContent = subtitle;
  }

  function renderIcon(icon) {
    const preview = $("icon-preview");
    const meta = $("icon-meta");
    if (icon) {
      preview.src = icon.url;
      const details = [
        icon.filename,
        icon.mime || "",
        icon.width && icon.height ? `${icon.width}×${icon.height}` : "",
        icon.byte_size ? `${icon.byte_size} bytes` : "",
      ].filter(Boolean);
      meta.textContent = details.join(" · ");
      if (icon.source_filename) {
        meta.textContent += ` · 源文件：${icon.source_filename}`;
      }
      $("icon-delete").disabled = false;
    } else {
      preview.src = PLACEHOLDER;
      meta.textContent = "未上传图标";
      $("icon-delete").disabled = true;
    }
  }

  function addSummaryRow(summary = {}) {
    const container = $("community-summaries");
    const row = document.createElement("div");
    row.className = "summary-row";

    const rune = document.createElement("input");
    rune.type = "text";
    rune.placeholder = "例如 Violent + Will";
    rune.className = "summary-rune";
    rune.value = summary.top_rune_set || "";

    const total = document.createElement("input");
    total.type = "number";
    total.min = "0";
    total.placeholder = "样本数";
    total.className = "summary-total";
    total.value = summary.total_builds_analyzed == null ? "" : String(summary.total_builds_analyzed);

    const primaryLabel = document.createElement("label");
    const primary = document.createElement("input");
    primary.type = "radio";
    primary.name = "summary-primary";
    primary.className = "summary-primary";
    primary.checked = Boolean(summary.is_primary);
    primaryLabel.append(primary, document.createTextNode("主记录"));

    const remove = document.createElement("button");
    remove.type = "button";
    remove.className = "ghost-button";
    remove.textContent = "移除";
    remove.addEventListener("click", () => {
      row.remove();
      ensureSummaryPrimary();
    });
    primary.addEventListener("change", () => {
      if (primary.checked) {
        container
          .querySelectorAll('.summary-primary')
          .forEach((input) => {
            if (input !== primary) input.checked = false;
          });
      }
    });

    row.append(rune, total, primaryLabel, remove);
    container.append(row);
    if (!container.querySelector(".summary-primary:checked")) {
      primary.checked = true;
    }
  }

  function ensureSummaryPrimary() {
    const container = $("community-summaries");
    if (!container.querySelector(".summary-row")) return;
    if (!container.querySelector(".summary-primary:checked")) {
      const first = container.querySelector(".summary-primary");
      if (first) first.checked = true;
    }
  }

  function renderSummaries(summaries) {
    const container = $("community-summaries");
    container.innerHTML = "";
    if (!summaries || !summaries.length) return;
    for (const summary of summaries) addSummaryRow(summary);
    ensureSummaryPrimary();
  }

  function setNullableInput(id, val) {
    setValue(id, val == null ? "" : val);
  }

  function renderStats(stats) {
    const fields = [
      ["stat-pick-count", "pick_count"],
      ["stat-win-count", "win_count"],
      ["stat-ban-count", "ban_count"],
      ["stat-lead-count", "lead_count"],
      ["stat-pick-rate", "pick_rate"],
      ["stat-win-rate", "win_rate"],
      ["stat-ban-rate", "ban_rate"],
      ["stat-lead-rate", "lead_rate"],
    ];
    for (const [id, key] of fields) {
      setNullableInput(id, stats ? stats[key] : null);
    }
  }

  function renderMonsterForm(monster) {
    state.editing = monster;
    state.selectedId = monster.id;
    state.isNew = false;
    state.iconFile = null;
    $("icon-file").value = "";
    setMonsterTitle(`${monster.name} · #${monster.id}`, "编辑魔灵资料、统计、标签、图标与噩梦对局。");
    $("monster-id").value = String(monster.id);
    $("monster-id").readOnly = true;
    setValue("monster-name", monster.name);
    setValue("monster-element", monster.element || "");
    setValue("monster-family", monster.family_id == null ? "" : String(monster.family_id));
    setNullableInput("monster-stars", monster.natural_stars);
    setNullableInput("monster-hp", monster.base_hp);
    setNullableInput("monster-atk", monster.base_attack);
    setNullableInput("monster-def", monster.base_defense);
    setNullableInput("monster-spd", monster.base_speed);
    setNullableInput("monster-crit", monster.crit_rate);
    setNullableInput("leader-attribute", monster.leader_skill?.attribute);
    setNullableInput("leader-amount", monster.leader_skill?.amount);
    setNullableInput("leader-area", monster.leader_skill?.area);
    renderTagCheckboxes((monster.tags || []).map((tag) => tag.key));
    renderSummaries(monster.community_summaries || []);
    renderStats(monster.stats);
    renderIcon(monster.icon);
    $("icon-section").classList.remove("hidden");
    $("nightmare-section").classList.remove("hidden");
    $("delete-monster").disabled = false;
    $("save-monster").textContent = "保存修改";
    document.querySelectorAll("#monster-list .monster-row").forEach((row) => {
      row.classList.toggle("active", Number(row.dataset.monsterId) === monster.id);
    });
  }

  function resetMonsterForm() {
    state.editing = null;
    state.selectedId = null;
    state.isNew = true;
    state.iconFile = null;
    setMonsterTitle("新建魔灵", "填写基础资料后创建；图标可在创建后上传。");
    $("monster-id").value = "";
    $("monster-id").readOnly = false;
    for (const id of [
      "monster-name", "monster-stars", "monster-hp", "monster-atk", "monster-def",
      "monster-spd", "monster-crit", "leader-attribute", "leader-amount", "leader-area",
      "stat-pick-count", "stat-win-count", "stat-ban-count", "stat-lead-count",
      "stat-pick-rate", "stat-win-rate", "stat-ban-rate", "stat-lead-rate",
    ]) {
      setValue(id, "");
    }
    setValue("monster-element", "");
    setValue("monster-family", "");
    renderTagCheckboxes([]);
    renderSummaries([{ is_primary: true }]);
    renderIcon(null);
    $("icon-file").value = "";
    $("icon-upload").disabled = true;
    $("icon-delete").disabled = true;
    $("icon-section").classList.add("hidden");
    $("nightmare-section").classList.add("hidden");
    $("delete-monster").disabled = true;
    $("save-monster").textContent = "创建魔灵";
    $("nightmare-list").innerHTML = "";
    document.querySelectorAll("#monster-list .monster-row").forEach((row) => {
      row.classList.remove("active");
    });
    $("monster-id").focus();
  }

  async function selectMonster(id) {
    const data = await api(`api/admin/monsters/${id}`);
    renderMonsterForm(data.monster);
    $("icon-upload").disabled = true;
    renderNightmaresLoading();
    await loadNightmares(id);
  }

  function collectSummaries() {
    const rows = Array.from(document.querySelectorAll("#community-summaries .summary-row"));
    const summaries = rows.map((row) => ({
      top_rune_set: row.querySelector(".summary-rune").value.trim() || null,
      total_builds_analyzed: parseIntField(
        row.querySelector(".summary-total").value,
        "社区统计样本数",
        { optional: true }
      ),
      is_primary: row.querySelector(".summary-primary").checked,
    }));
    if (summaries.length && !summaries.some((summary) => summary.is_primary)) {
      summaries[0].is_primary = true;
    }
    if (summaries.filter((summary) => summary.is_primary).length > 1) {
      throw new Error("社区统计只能有一个主记录");
    }
    return summaries;
  }

  function collectStats() {
    const fields = [
      ["stat-pick-count", "pick_count", "pick_count"],
      ["stat-win-count", "win_count", "win_count"],
      ["stat-ban-count", "ban_count", "ban_count"],
      ["stat-lead-count", "lead_count", "lead_count"],
      ["stat-pick-rate", "pick_rate", "pick_rate"],
      ["stat-win-rate", "win_rate", "win_rate"],
      ["stat-ban-rate", "ban_rate", "ban_rate"],
      ["stat-lead-rate", "lead_rate", "lead_rate"],
    ];
    if (!fields.some(([id]) => value(id) !== "")) return null;
    const stats = {};
    for (const [id, key, label] of fields) {
      if (key.endsWith("_count")) {
        stats[key] = parseIntField(value(id), label, { optional: true });
      } else {
        stats[key] = parseFloatField(value(id), label);
      }
    }
    return stats;
  }

  function collectMonsterPayload() {
    const isNew = state.isNew;
    const id = isNew
      ? parseIntField(value("monster-id"), "魔灵 ID", { optional: false })
      : state.selectedId;
    const name = value("monster-name");
    if (!name) throw new Error("魔灵名称不能为空");
    const element = value("monster-element");
    if (!element) throw new Error("请选择元素");
    const family = value("monster-family");
    const attr = value("leader-attribute");
    const amount = optionalIntValue(value("leader-amount"), "队长技能数值");
    const area = value("leader-area");
    const leaderSkill =
      attr === "" && amount == null && area === ""
        ? null
        : { attribute: attr || null, amount, area: area || null };
    return {
      id,
      name,
      element,
      family_id: family ? Number(family) : null,
      natural_stars: optionalIntValue(value("monster-stars"), "自然星级"),
      base_hp: optionalIntValue(value("monster-hp"), "体力"),
      base_attack: optionalIntValue(value("monster-atk"), "攻击"),
      base_defense: optionalIntValue(value("monster-def"), "防御"),
      base_speed: optionalIntValue(value("monster-spd"), "速度"),
      crit_rate: optionalIntValue(value("monster-crit"), "暴击率"),
      leader_skill: leaderSkill,
      tags: checkedTagKeys(),
      community_summaries: collectSummaries(),
      stats: collectStats(),
    };
  }

  async function saveMonster() {
    const payload = collectMonsterPayload();
    const isNew = state.isNew;
    const data = isNew
      ? await jsonApi("api/admin/monsters", "POST", payload)
      : await jsonApi(`api/admin/monsters/${state.selectedId}`, "PUT", payload);
    renderMonsterForm(data.monster);
    $("icon-upload").disabled = !state.iconFile;
    await loadMonsterList();
    renderNightmaresLoading();
    await loadNightmares(data.monster.id);
    await loadAllMonsterOptions();
    notice(isNew ? `已创建魔灵 #${data.monster.id}` : `已保存魔灵 #${data.monster.id}`, "success");
  }

  async function deleteMonster() {
    if (!state.selectedId) return;
    const monster = state.editing;
    const label = monster ? `${monster.name} (#${state.selectedId})` : `#${state.selectedId}`;
    if (!window.confirm(`确定删除魔灵 ${label}？其统计、标签关联、噩梦对局和图标也会一起删除。`)) {
      return;
    }
    await api(`api/admin/monsters/${state.selectedId}`, { method: "DELETE" });
    state.selectedId = null;
    state.editing = null;
    await loadMonsterList();
    if (state.monsters.length) {
      await selectMonster(state.monsters[0].id);
    } else {
      resetMonsterForm();
    }
    await loadAllMonsterOptions();
    notice(`已删除魔灵 ${label}`, "success");
  }

  // ------------------------------------------------------------------
  // Icons
  // ------------------------------------------------------------------

  function readFileAsDataURL(file) {
    return new Promise((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result || ""));
      reader.onerror = () => reject(new Error("无法读取图片文件"));
      reader.readAsDataURL(file);
    });
  }

  function previewIconFile() {
    const file = $("icon-file").files?.[0];
    state.iconFile = file || null;
    $("icon-upload").disabled = !file || !state.selectedId;
    if (!file) {
      renderIcon(state.editing?.icon || null);
      return;
    }
    const objectUrl = URL.createObjectURL(file);
    $("icon-preview").src = objectUrl;
    $("icon-meta").textContent = `待上传：${file.name}`;
  }

  async function uploadIcon() {
    if (!state.selectedId) {
      notice("请先保存魔灵，再上传图标", "error");
      return;
    }
    const file = $("icon-file").files?.[0];
    if (!file) {
      notice("请选择图片文件", "error");
      return;
    }
    const dataUrl = await readFileAsDataURL(file);
    const data = await jsonApi(`api/admin/monsters/${state.selectedId}/icon`, "PUT", {
      image_base64: dataUrl,
      filename: file.name,
    });
    state.iconFile = null;
    $("icon-file").value = "";
    renderMonsterForm(data.monster);
    $("icon-upload").disabled = true;
    await loadMonsterList();
    notice("图标已更新并进入图像匹配索引", "success");
  }

  async function deleteIcon() {
    if (!state.selectedId) return;
    if (!window.confirm(`确定删除魔灵 #${state.selectedId} 的图标？`)) return;
    const data = await api(`api/admin/monsters/${state.selectedId}/icon`, { method: "DELETE" });
    renderMonsterForm(data.monster);
    $("icon-upload").disabled = !state.iconFile;
    await loadMonsterList();
    notice("图标已删除", "success");
  }

  // ------------------------------------------------------------------
  // Nightmare matchups
  // ------------------------------------------------------------------

  function renderNightmaresLoading() {
    $("nightmare-list").innerHTML =
      '<tr><td colspan="6" class="table-empty">正在加载噩梦对局…</td></tr>';
    $("nightmare-count").textContent = "";
  }

  function nightmareRow(row) {
    const tr = document.createElement("tr");
    tr.dataset.nightmareId = String(row.id);
    tr.innerHTML = `
      <td><input class="opponent-input nm-opp1" list="monster-options" inputmode="numeric" value="${esc(row.opponent1_monster_id)}"><div class="muted">${esc(row.opponent1_name || "")}</div></td>
      <td><input class="opponent-input nm-opp2" list="monster-options" inputmode="numeric" value="${esc(row.opponent2_monster_id)}"><div class="muted">${esc(row.opponent2_name || "")}</div></td>
      <td><input class="nm-win-rate" type="number" step="any" min="0" max="1" value="${row.win_rate == null ? "" : esc(row.win_rate)}"></td>
      <td><input class="nm-win-total" type="number" min="0" value="${row.win_total == null ? "" : esc(row.win_total)}"></td>
      <td><input class="nm-pick-total" type="number" min="0" value="${row.pick_total == null ? "" : esc(row.pick_total)}"></td>
      <td>
        <div class="cell-actions">
          <button class="ghost-button" type="button" data-nightmare-action="save">保存</button>
          <button class="ghost-button danger" type="button" data-nightmare-action="delete">删除</button>
        </div>
      </td>`;
    return tr;
  }

  async function loadNightmares(monsterID) {
    const body = $("nightmare-list");
    try {
      const data = await api(`api/admin/nightmare?monster_id=${encodeURIComponent(monsterID)}`);
      const rows = data.nightmares || [];
      body.innerHTML = "";
      if (!rows.length) {
        body.innerHTML = '<tr><td colspan="6" class="table-empty">暂无噩梦对局</td></tr>';
      } else {
        for (const row of rows) body.append(nightmareRow(row));
      }
      $("nightmare-count").textContent = `共 ${rows.length} 条`;
    } catch (err) {
      body.innerHTML = '<tr><td colspan="6" class="table-empty">无法加载噩梦对局</td></tr>';
      throw err;
    }
  }

  function collectNightmareFromRow(row, monsterID) {
    return {
      monster_id: monsterID,
      opponent1_monster_id: parseIntField(row.querySelector(".nm-opp1").value, "对手 1 ID", { optional: false }),
      opponent2_monster_id: parseIntField(row.querySelector(".nm-opp2").value, "对手 2 ID", { optional: false }),
      win_rate: parseFloatField(row.querySelector(".nm-win-rate").value, "Win 率"),
      win_total: parseIntField(row.querySelector(".nm-win-total").value, "Win 次数", { optional: true }),
      pick_total: parseIntField(row.querySelector(".nm-pick-total").value, "Pick 次数", { optional: true }),
    };
  }

  function collectNightmareAdd(monsterID) {
    return {
      monster_id: monsterID,
      opponent1_monster_id: parseIntField(value("nm-add-opp1"), "对手 1 ID", { optional: false }),
      opponent2_monster_id: parseIntField(value("nm-add-opp2"), "对手 2 ID", { optional: false }),
      win_rate: parseFloatField(value("nm-add-win-rate"), "Win 率"),
      win_total: optionalIntValue(value("nm-add-win-total"), "Win 次数"),
      pick_total: optionalIntValue(value("nm-add-pick-total"), "Pick 次数"),
    };
  }

  async function saveNightmareRow(row) {
    if (!state.selectedId) return;
    const id = Number(row.dataset.nightmareId);
    const payload = collectNightmareFromRow(row, state.selectedId);
    const data = await api(`api/admin/nightmare/${id}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    const tr = nightmareRow(data.nightmare);
    row.replaceWith(tr);
    notice("噩梦对局已保存", "success");
  }

  async function deleteNightmareRow(row) {
    if (!window.confirm("确定删除这条噩梦对局？")) return;
    const id = Number(row.dataset.nightmareId);
    await api(`api/admin/nightmare/${id}`, { method: "DELETE" });
    await loadNightmares(state.selectedId);
    notice("噩梦对局已删除", "success");
  }

  async function addNightmare() {
    if (!state.selectedId) return;
    const payload = collectNightmareAdd(state.selectedId);
    await jsonApi("api/admin/nightmare", "POST", payload);
    for (const id of ["nm-add-opp1", "nm-add-opp2", "nm-add-win-rate", "nm-add-win-total", "nm-add-pick-total"]) {
      setValue(id, "");
    }
    await loadNightmares(state.selectedId);
    notice("噩梦对局已添加", "success");
  }

  // ------------------------------------------------------------------
  // Tags / families management
  // ------------------------------------------------------------------

  function resetTagForm() {
    state.tagEditing = null;
    setValue("tag-key", "");
    setValue("tag-label", "");
    setValue("tag-category", "");
    setValue("tag-description", "");
    setValue("tag-sort", "");
    $("tag-key").disabled = false;
    $("tag-form-title").textContent = "新增标签";
    $("tag-save").textContent = "保存标签";
  }

  function editTag(key) {
    const tag = (state.lookups?.tags || []).find((item) => item.key === key);
    if (!tag) return;
    state.tagEditing = key;
    setValue("tag-key", tag.key);
    setValue("tag-label", tag.label);
    setValue("tag-category", tag.category || "");
    setValue("tag-description", tag.description || "");
    setValue("tag-sort", tag.sort_order == null ? "" : tag.sort_order);
    $("tag-key").disabled = true;
    $("tag-form-title").textContent = `编辑标签 · ${tag.key}`;
    $("tag-save").textContent = "保存修改";
  }

  async function saveTag() {
    const key = state.tagEditing || value("tag-key");
    if (!key) throw new Error("标签 key 不能为空");
    if (!value("tag-label")) throw new Error("标签名称不能为空");
    const payload = {
      key,
      label: value("tag-label"),
      category: value("tag-category") || null,
      description: value("tag-description") || null,
      sort_order: optionalIntValue(value("tag-sort"), "排序"),
    };
    if (state.tagEditing) {
      await jsonApi(`api/admin/tags/${encodeURIComponent(state.tagEditing)}`, "PUT", payload);
    } else {
      await jsonApi("api/admin/tags", "POST", payload);
    }
    await refreshLookups();
    resetTagForm();
    notice(`已保存标签 ${key}`, "success");
  }

  async function deleteTag(key) {
    if (!window.confirm(`确定删除标签 ${key}？所有魔灵上的该标签会被移除。`)) return;
    await api(`api/admin/tags/${encodeURIComponent(key)}`, { method: "DELETE" });
    if (state.tagEditing === key) resetTagForm();
    await refreshLookups();
    notice(`已删除标签 ${key}`, "success");
  }

  function resetFamilyForm() {
    state.familyEditing = null;
    setValue("family-name", "");
    setValue("family-external-id", "");
    setValue("family-notes", "");
    $("family-form-title").textContent = "新增家族";
    $("family-save").textContent = "保存家族";
  }

  function editFamily(id) {
    const family = (state.lookups?.families || []).find((item) => Number(item.id) === Number(id));
    if (!family) return;
    state.familyEditing = family.id;
    setValue("family-name", family.name);
    setValue("family-external-id", family.external_id == null ? "" : family.external_id);
    setValue("family-notes", family.notes || "");
    $("family-form-title").textContent = `编辑家族 · #${family.id}`;
    $("family-save").textContent = "保存修改";
  }

  async function saveFamily() {
    const name = value("family-name");
    if (!name) throw new Error("家族名称不能为空");
    const payload = {
      name,
      external_id: optionalIntValue(value("family-external-id"), "外部 ID"),
      notes: value("family-notes") || null,
    };
    if (state.familyEditing != null) {
      await jsonApi(`api/admin/families/${state.familyEditing}`, "PUT", payload);
    } else {
      await jsonApi("api/admin/families", "POST", payload);
    }
    await refreshLookups();
    resetFamilyForm();
    notice(`已保存家族 ${name}`, "success");
  }

  async function deleteFamily(id) {
    const family = (state.lookups?.families || []).find((item) => Number(item.id) === Number(id));
    const label = family ? family.name : `#${id}`;
    if (
      !window.confirm(
        `确定删除家族 ${label}？引用它的魔灵会被设为“无家族”。魔灵本身不会被删除。`
      )
    ) {
      return;
    }
    await api(`api/admin/families/${id}`, { method: "DELETE" });
    if (state.familyEditing === Number(id)) resetFamilyForm();
    await refreshLookups();
    notice(`已删除家族 ${label}`, "success");
  }

  // ------------------------------------------------------------------
  // Wiring
  // ------------------------------------------------------------------

  function bindEvents() {
    document.querySelectorAll(".admin-tab").forEach((button) => {
      button.addEventListener("click", () => activateTab(button.dataset.tab));
    });

    $("admin-refresh").addEventListener("click", () =>
      run(async () => {
        await refreshLookups();
        await loadAllMonsterOptions();
        await loadMonsterList();
        if (state.selectedId) await selectMonster(state.selectedId);
        notice("数据已刷新", "success");
      })
    );

    $("monster-search").addEventListener(
      "input",
      debounce(() => {
        state.monsterQuery = $("monster-search").value.trim();
        state.monsterOffset = 0;
        run(() => loadMonsterList());
      }, 250)
    );
    $("new-monster").addEventListener("click", () => {
      resetMonsterForm();
      notice("正在新建魔灵", "info");
    });
    $("monster-prev").addEventListener("click", () =>
      run(async () => {
        state.monsterOffset = Math.max(0, state.monsterOffset - state.monsterLimit);
        await loadMonsterList();
      })
    );
    $("monster-next").addEventListener("click", () =>
      run(async () => {
        if (state.monsterOffset + state.monsterLimit < state.monsterTotal) {
          state.monsterOffset += state.monsterLimit;
          await loadMonsterList();
        }
      })
    );
    $("save-monster").addEventListener("click", () => run(saveMonster));
    $("delete-monster").addEventListener("click", () => run(deleteMonster));

    $("add-summary").addEventListener("click", () => {
      addSummaryRow({ is_primary: false });
    });

    $("icon-file").addEventListener("change", previewIconFile);
    $("icon-upload").addEventListener("click", () => run(uploadIcon));
    $("icon-delete").addEventListener("click", () => run(deleteIcon));

    $("nightmare-list").addEventListener("click", (event) => {
      const button = event.target.closest("button[data-nightmare-action]");
      if (!button) return;
      const row = button.closest("tr[data-nightmare-id]");
      if (!row) return;
      if (button.dataset.nightmareAction === "save") {
        run(() => saveNightmareRow(row));
      } else if (button.dataset.nightmareAction === "delete") {
        run(() => deleteNightmareRow(row));
      }
    });
    $("nm-add-button").addEventListener("click", () => run(addNightmare));

    $("tag-list").addEventListener("click", (event) => {
      const button = event.target.closest("button[data-tag-action]");
      if (!button) return;
      if (button.dataset.tagAction === "edit") {
        editTag(button.dataset.key);
      } else if (button.dataset.tagAction === "delete") {
        run(() => deleteTag(button.dataset.key));
      }
    });
    $("tag-save").addEventListener("click", () => run(saveTag));
    $("tag-cancel").addEventListener("click", resetTagForm);

    $("family-list").addEventListener("click", (event) => {
      const button = event.target.closest("button[data-family-action]");
      if (!button) return;
      if (button.dataset.familyAction === "edit") {
        editFamily(Number(button.dataset.id));
      } else if (button.dataset.familyAction === "delete") {
        run(() => deleteFamily(Number(button.dataset.id)));
      }
    });
    $("family-save").addEventListener("click", () => run(saveFamily));
    $("family-cancel").addEventListener("click", resetFamilyForm);
  }

  function debounce(fn, wait) {
    let timer = null;
    return (...args) => {
      clearTimeout(timer);
      timer = setTimeout(() => fn.apply(null, args), wait);
    };
  }

  async function init() {
    bindEvents();
    await refreshLookups();
    await loadAllMonsterOptions();
    await loadMonsterList();
    if (state.selectedId == null && !state.isNew && state.monsters.length) {
      await selectMonster(state.monsters[0].id);
    }
  }

  run(init);
})();
