(() => {
  const $ = (id) => document.getElementById(id);
  const jobsEl = $("jobs");
  const logEl = $("log");
  const connEl = $("conn");
  const lastIdEl = $("last-id");
  const titleEl = $("stream-title");
  const cancelEl = $("cancel");
  const errorEl = $("error");

  let selected = null;
  let source = null;
  let terminal = false;
  let loadingJobs = false;

  async function api(path, opts) {
    const res = await fetch(path, opts);
    const body = await res.json().catch(() => ({}));
    if (!res.ok) {
      throw new Error(body.detail || body.title || res.statusText);
    }
    return body;
  }

  function setConn(text, cls) {
    connEl.textContent = text;
    connEl.className = cls || "";
  }

  function clearLog() {
    logEl.replaceChildren();
  }

  function appendLine(text, cls) {
    const line = document.createElement("span");
    line.className = "line" + (cls ? " " + cls : "");
    const time = document.createElement("span");
    time.className = "t";
    time.textContent = new Date().toLocaleTimeString() + " ";
    line.append(time, document.createTextNode(text));
    logEl.append(line);
    logEl.scrollTop = logEl.scrollHeight;
  }

  function badge(status) {
    const span = document.createElement("span");
    span.className = "badge " + status;
    span.textContent = status;
    return span;
  }

  async function loadJobs() {
    if (loadingJobs) return;
    loadingJobs = true;
    try {
      const body = await api("/api/jobs?limit=50");
      const jobs = body.jobs || [];
      const scrollTop = jobsEl.scrollTop;
      jobsEl.replaceChildren();
      if (jobs.length === 0) {
        const li = document.createElement("li");
        li.className = "empty";
        li.textContent = "No jobs yet.";
        jobsEl.append(li);
        return;
      }
      for (const job of jobs) {
        const li = document.createElement("li");
        li.dataset.id = job.id;
        if (job.id === selected) li.classList.add("selected");

        const left = document.createElement("div");
        const name = document.createElement("div");
        name.className = "job-name";
        name.textContent = job.name;
        const meta = document.createElement("div");
        meta.className = "job-meta";
        const progress = job.status === "running" ? ` · ${job.current_step}/${job.steps}` : "";
        meta.textContent = job.id + progress;
        left.append(name, meta);

        const right = document.createElement("div");
        right.append(badge(job.status));

        li.append(left, right);
        li.addEventListener("click", () => selectJob(job.id));
        jobsEl.append(li);
      }
      jobsEl.scrollTop = scrollTop;
    } catch (err) {
      appendLine("list jobs: " + err.message, "error");
    } finally {
      loadingJobs = false;
    }
  }

  function selectJob(id) {
    selected = id;
    terminal = false;
    titleEl.textContent = "Event stream";
    cancelEl.disabled = false;
    clearLog();
    lastIdEl.textContent = "none";
    for (const li of jobsEl.children) {
      li.classList.toggle("selected", li.dataset.id === id);
    }
    openStream(id);
  }

  function openStream(id) {
    if (source) source.close();
    setConn("connecting", "retry");
    source = new EventSource(`/api/jobs/${id}/events`);

    source.onopen = () => {
      setConn("live", "live");
      loadJobs();
    };
    source.onerror = () => {
      if (terminal) return;
      setConn("reconnecting", "retry");
    };

    source.addEventListener("status", (event) => {
      lastIdEl.textContent = event.lastEventId || "none";
      let data = {};
      try { data = JSON.parse(event.data); } catch (_) {}
      appendLine(`status: ${data.status}` + (data.error ? ` (${data.error})` : ""), "status");
      if (["succeeded", "failed", "cancelled"].includes(data.status)) {
        terminal = true;
        cancelEl.disabled = true;
        source.close();
        setConn("done", data.status === "succeeded" ? "live" : "retry");
        loadJobs();
      }
    });

    source.addEventListener("log", (event) => {
      lastIdEl.textContent = event.lastEventId || "none";
      let data = {};
      try { data = JSON.parse(event.data); } catch (_) {}
      const level = data.level || "info";
      appendLine((data.step ? `[${data.step}] ` : "") + (data.message || event.data), level === "error" ? "error" : "");
    });
  }

  $("create").addEventListener("submit", async (event) => {
    event.preventDefault();
    errorEl.textContent = "";
    const payload = {
      name: $("name").value.trim(),
      steps: Number($("steps").value || 5),
    };
    const failAt = Number($("failAt").value || 0);
    if (failAt > 0) payload.fail_at = failAt;

    try {
      const body = await api("/api/jobs", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify(payload),
      });
      await loadJobs();
      selectJob(body.id);
    } catch (err) {
      errorEl.textContent = err.message;
    }
  });

  cancelEl.addEventListener("click", async () => {
    if (!selected) return;
    try {
      await api(`/api/jobs/${selected}/cancel`, {method: "POST"});
      appendLine("cancellation requested", "status");
    } catch (err) {
      errorEl.textContent = err.message;
    }
  });

  loadJobs();
  setInterval(() => {
    if (!document.hidden) loadJobs();
  }, 2000);
  window.addEventListener("focus", loadJobs);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) loadJobs();
  });

  const initial = new URLSearchParams(location.search).get("job");
  if (initial) selectJob(initial);
})();
