// An isolated HTTPS edge. Trust only the certificate generated for this
// run and map the guest name to loopback without using external DNS.
import { execFileSync } from "node:child_process";
import { createHash, X509Certificate } from "node:crypto";
import { once } from "node:events";
import { readFileSync } from "node:fs";
import { request } from "node:http";
import { createServer, request as httpsRequest } from "node:https";
import { createServer as reserve, type Server } from "node:net";
import { join } from "node:path";

async function listen(server: Server) {
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("Invalid test socket");
  return address.port;
}

export async function guestProxy(dir: string) {
  const host = "guest.example.test";
  const keyFile = join(dir, "key.pem");
  const certFile = join(dir, "cert.pem");
  execFileSync("openssl", ["req", "-x509", "-newkey", "rsa:2048", "-nodes",
    "-keyout", keyFile, "-out", certFile, "-days", "1", "-subj", "/CN=" + host,
    "-addext", "subjectAltName=DNS:" + host], { stdio: "ignore" });
  const cert = readFileSync(certFile);
  const spki = new X509Certificate(cert).publicKey.export({ type: "spki", format: "der" });
  const pin = createHash("sha256").update(spki).digest("base64");
  const slot = reserve();
  const upstream = await listen(slot);
  const edge = createServer({ key: readFileSync(keyFile), cert }, (r, w) => {
    const req = request({
      host: "127.0.0.1", port: upstream, path: r.url, method: r.method,
      headers: { ...r.headers, "x-forwarded-proto": "https" },
    }, response => {
      w.writeHead(response.statusCode!, response.headers);
      response.pipe(w);
    });
    req.on("error", () => w.destroy());
    r.pipe(req);
  });
  const port = await listen(edge);
  slot.close();
  await once(slot, "close");
  const origin = "https://" + host + ":" + port;
  return {
    origin,
    browserArgs: ["--host-resolver-rules=MAP " + host + " 127.0.0.1",
      "--ignore-certificate-errors-spki-list=" + pin, "--no-proxy-server"],
    flags: ["-guest-origin", origin, "-guest-port", String(upstream)],
    wake() {
      return httpsRequest({
        host: "127.0.0.1", servername: host, port, ca: cert, method: "GET",
        path: "/guest/wake", headers: { Host: host + ":" + port },
      });
    },
    post(route: string, key: string, api: "guest" | "remote" = "guest") {
      return httpsRequest({
        host: "127.0.0.1", servername: host, port, ca: cert, method: "POST",
        path: "/api/" + api + "/" + route, headers: { Host: host + ":" + port,
          "X-Agent-Client": "1", Authorization: "Bearer " + key, "Content-Type": "application/json" },
      });
    },
    close() { edge.close(); edge.closeAllConnections(); },
  };
}
