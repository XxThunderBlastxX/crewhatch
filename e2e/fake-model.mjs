// Pretends to be Anthropic's API, so the whole app and the real Claude Code can
// be tested without a key. It follows a fixed script and costs nothing.
import http from "node:http";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function script(body) {
  const tools = (body.tools ?? []).map((t) => t.name);
  const turns = body.messages.filter((m) => m.role === "assistant").length;
  const flat = JSON.stringify(body.messages);
  if (tools.includes("Edit") || tools.includes("Write")) {
    const cwd = /(?:working directory|cwd)[^/]*(\/[^\s"\\<]+)/i.exec(JSON.stringify(body.system ?? "") + flat)?.[1] ?? ".";
    const file = `${cwd}/greet.js`;
    const steps = [
      [{ text: "I'll read the greeting code first." }, { tool: "Read", input: { file_path: file } }],
      [{ text: "The name isn't trimmed, so I'll fix that." }, { tool: "Edit", input: { file_path: file, old_string: "return `Hello ${name}`;", new_string: "return `Hello ${name.trim()}`;" } }],
      [{ tool: "Bash", input: { command: "git diff --stat", description: "Check the change" } }],
      [{ text: "Fixed. `greet` now trims spaces around the name. I didn't run any tests, because this repository has none." }],
    ];
    return steps[Math.min(turns, 3)];
  }
  if (tools.includes("propose_coding_job")) {
    const last = JSON.stringify(body.messages.at(-1));
    if (last.includes("tool_result")) return [{ text: "The task is below. Press **Start on my computer** when it looks right." }];
    if (/fix|build|add/i.test(last)) return [{ text: "This looks like a small fix." }, { tool: "propose_coding_job", input: { computer: "Laptop", repo: "shop", agent: "claude-code", task: "Trim spaces around the name in greet.js.\nCheck: greet(' Asha ') returns 'Hello Asha'." } }];
  }
  const hr = tools.filter((t) => t.startsWith("hr_records-"));
  if (hr.length) {
    const last = body.messages.at(-1);
    const words = JSON.stringify(last.content);
    const answer = Array.isArray(last.content) && last.content.find((c) => c.type === "tool_result");
    const text = answer && (typeof answer.content === "string" ? answer.content : answer.content.map((c) => c.text ?? "").join("\n"));
    const tool = (n) => hr.find((t) => t.endsWith(n));
    if (text?.startsWith("Not done yet")) return [{ text: "Here's the entry for Priya. Approve it below if it looks right." }];
    if (text) return [{ text: `Here's what the records say:\n\n\`\`\`\n${text.trim()}\n\`\`\`` }];
    if (words.includes("The actions you asked for were decided")) return [{ text: "Priya is in the records. Next, shall I draft her first-week checklist?" }];
    if (/add /i.test(words.slice(words.lastIndexOf(": "))))
      return tool("add_row")
        ? [{ tool: tool("add_row"), input: { sheet: "People", values: { Name: "Priya Shah", Role: "Product designer", Team: "Design", "Start date": "2027-01-11", Status: "Joining" } } }]
        : [{ tool: tool("add_person"), input: { name: "Priya Shah", role: "Product designer" } }];
    return [{ text: "Let me check." }, tool("read_rows") ? { tool: tool("read_rows"), input: { sheet: "People" } } : { tool: tool("list_people"), input: {} }];
  }
  if (/competitor/i.test(flat)) return [{ text: "Three to watch, from what I know. Please check the prices, because I can't search the web yet.\n\n| Company | Angle | Starting price |\n|---|---|---|\n| Northwind | Easy setup | about $29 (a guess) |\n| Fabrikam | Big teams | about $99 (a guess) |\n| Contoso | Open source | free |\n\nAsk @Sales which of them comes up in calls." }];
  return [{ text: "Got it. Tell me a little more and I'll get going." }];
}

http.createServer(async (req, res) => {
  let raw = "";
  for await (const c of req) raw += c;
  if (req.method !== "POST" || !req.url.startsWith("/v1/messages")) return res.writeHead(404).end("{}");
  if (req.url.includes("count_tokens")) return res.writeHead(200, { "content-type": "application/json" }).end('{"input_tokens":10}');
  const body = JSON.parse(raw);
  const blocks = script(body);
  const usage = { input_tokens: 10, output_tokens: 10, cache_creation_input_tokens: 0, cache_read_input_tokens: 0 };
  const stop = blocks.some((b) => b.tool) ? "tool_use" : "end_turn";
  const id = "msg_" + Math.random().toString(36).slice(2);
  const content = blocks.map((b, i) => (b.tool ? { type: "tool_use", id: `toolu_${id}_${i}`, name: b.tool, input: b.input } : { type: "text", text: b.text }));
  const base = { id, type: "message", role: "assistant", model: body.model, stop_sequence: null, usage };
  if (!body.stream) return res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ ...base, content, stop_reason: stop }));
  res.writeHead(200, { "content-type": "text/event-stream" });
  const say = (type, d) => res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...d })}\n\n`);
  say("message_start", { message: { ...base, content: [], stop_reason: null } });
  for (const [index, b] of content.entries()) {
    if (b.type === "text") {
      say("content_block_start", { index, content_block: { type: "text", text: "" } });
      for (const word of b.text.match(/\S+\s*|\s+/g)) { say("content_block_delta", { index, delta: { type: "text_delta", text: word } }); await sleep(25); }
    } else {
      say("content_block_start", { index, content_block: { ...b, input: {} } });
      say("content_block_delta", { index, delta: { type: "input_json_delta", partial_json: JSON.stringify(b.input) } });
      await sleep(300);
    }
    say("content_block_stop", { index });
  }
  say("message_delta", { delta: { stop_reason: stop, stop_sequence: null }, usage: { output_tokens: 10 } });
  say("message_stop", {});
  res.end();
}).listen(Number(process.env.PORT ?? 4010), "127.0.0.1", () => console.log("fake model ready"));
