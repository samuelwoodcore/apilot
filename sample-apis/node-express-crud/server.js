const express = require("express");

const app = express();
app.use(express.json());

let users = [{ id: 1, name: "Sam", email: "sam@example.com" }];

app.get("/users", (req, res) => {
  res.json(users);
});

app.get("/users/:id", (req, res) => {
  const id = Number(req.params.id);
  const user = users.find((u) => u.id === id);
  if (!user) return res.status(404).json({ error: "not found" });
  res.json({ success: true, data: user });
});

app.post("/users", (req, res) => {
  const requestId = req.get("x-request-id");
  if (!requestId) {
    return res.status(400).json({ success: false, error: "missing x-request-id header" });
  }
  const next = {
    id: Date.now(),
    name: req.body.name || "unknown",
    email: req.body.email || "unknown@example.com",
  };
  users.push(next);
  res.status(201).json({ success: true, message: "created", data: next });
});

app.put("/users/:id", (req, res) => {
  const id = Number(req.params.id);
  users = users.map((u) => (u.id === id ? { ...u, name: req.body.name || u.name } : u));
  res.json({ ok: true });
});

app.patch("/users/:id", (req, res) => {
  const id = Number(req.params.id);
  users = users.map((u) => (u.id === id ? { ...u, ...req.body } : u));
  res.json({ ok: true });
});

app.delete("/users/:id", (req, res) => {
  const id = Number(req.params.id);
  users = users.filter((u) => u.id !== id);
  res.status(204).send();
});

app.post("/userplay/send", (req, res) => {
  res.json({ ok: true, action: "send", payload: req.body || {} });
});

app.post("/userplay/trigger", (req, res) => {
  res.json({ ok: true, action: "trigger" });
});

app.post("/userplay/manual/trigger", (req, res) => {
  res.json({ ok: true, action: "manual-trigger" });
});

app.post("/userplay/manual/sign", (req, res) => {
  res.json({ ok: true, action: "manual-sign" });
});

app.post("/userplay/manual/trigger/callback", (req, res) => {
  res.json({ ok: true, action: "manual-trigger-callback" });
});

app.listen(4000, () => {
  console.log("node-express-crud listening on :4000");
});
