package secrets

import "testing"

func TestByName(t *testing.T) {
	yes := []string{
		"ssh/ssh_host_rsa_key", "ssl/private/x.key", "netplan/90-NM-b5c1.yaml",
		"NetworkManager/system-connections/home.nmconnection", "a/.env", "credstore",
		"ppp/chap-secrets", "x/api-token", "cert.pem", "a/token", "a/access_token.json", "a/.token",
	}
	no := []string{
		"example/local.conf", "hosts", "systemd/example-generator.conf", "example/config.toml",
		"php/8.5/fpm/pool.d/example.conf", "php/8.5/mods-available/tokenizer.ini", "ssh/ssh_host_rsa_key.pub", "udev/rules.d/90-example.rules",
	}
	for _, p := range yes {
		if ByName(p) == "" {
			t.Errorf("%s should match by name", p)
		}
	}
	for _, p := range no {
		if ByName(p) != "" {
			t.Errorf("%s should not match by name", p)
		}
	}
}

func TestByContent(t *testing.T) {
	yes := []string{
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc",
		"password=hunter2", "PASSWORD = x", `password: "x"`, "psk=abcdef", `"client_secret": "x"`,
		"key AKIAABCDEFGHIJKLMNOP", "-o Acquire::http::Proxy=http://user:pw@host:3128", "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB",
		"ExecStart=/usr/bin/cloudflared tunnel run --token eyJhIjoiYiJ9", "ExecStart=/x --api-key=abc",
		"ExecStart=/x --client-secret abc123", "ExecStart=/x --auth-key tskey-abc",
		"sk_live_" + "abcdefghijklmnopqrstuvwx", "sbp_" + "0123456789abcdef0123456789abcdef01234567",
	}
	no := []string{
		"[main]\nmode = example\nlevel = 2\n",
		"127.0.0.1 localhost\n::1 ip6-localhost\n",
		"[Unit]\nDescription=Example\nAfter=network.target\n",
		"# password hashing is configured elsewhere\n",
		"ExecStart=/usr/bin/example-sync --interval 60 --verbose\n",
		"ExecStart=/usr/bin/example --no-password-prompt\n",
	}
	for _, s := range yes {
		if !ByContent([]byte(s)) {
			t.Errorf("%q should match", s)
		}
	}
	for _, s := range no {
		if ByContent([]byte(s)) {
			t.Errorf("%q should not match", s)
		}
	}
}
