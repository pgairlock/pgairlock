// A throwaway npm registry on 127.0.0.1 for packaging/smoke.sh. It holds one package in memory.
// Prints its URL when it is ready.
import { createServer } from "node:http";

const doc = { name: "pgairlock", "dist-tags": {}, versions: {} };
const tarballs = {};

const server = createServer(async (req, res) => {
  const send = (code, body) => res.writeHead(code).end(Buffer.isBuffer(body) ? body : JSON.stringify(body));
  const path = new URL(req.url, "http://localhost").pathname;
  if (req.method === "PUT" && path === "/pgairlock") {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    const body = JSON.parse(Buffer.concat(chunks));
    for (const version of Object.keys(body.versions)) {
      if (doc.versions[version]) return send(403, { error: `${version} is already published` });
    }
    Object.assign(doc.versions, body.versions);
    Object.assign(doc["dist-tags"], body["dist-tags"]);
    for (const [name, a] of Object.entries(body._attachments)) tarballs[`/pgairlock/-/${name}`] = Buffer.from(a.data, "base64");
    return send(201, { ok: true });
  }
  if (tarballs[path]) return send(200, tarballs[path]);
  if (path === "/pgairlock" && Object.keys(doc.versions).length) return send(200, doc);
  const spec = path.match(/^\/pgairlock\/([^/]+)$/)?.[1];
  const found = doc.versions[doc["dist-tags"][spec] ?? spec];
  return found ? send(200, found) : send(404, { error: "not found" });
});
server.listen(0, "127.0.0.1", () => console.log(`http://127.0.0.1:${server.address().port}`));
