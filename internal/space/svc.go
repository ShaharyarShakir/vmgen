package space

import (
	"fmt"
	"strconv"
	"strings"
)

// Services, environment variables and the desktop of a space: the parts that need no ssh, shared by the CLI and the web UI.

// SvcList is every service a space can have, in the order they are offered.
var SvcList = []string{"postgres", "postgres16", "postgres18", "pgvector", "pgvector16", "pgvector18", "mysql", "redis", "mongo", "minio", "rabbitmq", "mailpit", "nats"}

type SvcDef struct {
	Image string
	CPort int
	Vol   string
	Run   []string // extra "run" arguments (environment)
	Args  []string // arguments for the image
	XPort int      // a second port (a web console) published when free
	Exp   func(db string, p int) []string
	// Ready is a command run inside the container that succeeds when the service accepts connections;
	// Post lists commands (run after Ready, %DB% replaced) that finish the setup: create the database,
	// enable an extension. Both are idempotent, so they are safe on every start.
	Ready []string
	Post  [][]string
	// Template names a data folder that can be prepared once per image (initdb is the slow part of a
	// first start) and copied for every space: "" for none.
	Template string
}

// SvcFamily groups services that provide the same thing and the same environment variables: a space
// has at most one of postgres, postgres16, postgres18, pgvector...
func SvcFamily(name string) string {
	if strings.HasPrefix(name, "postgres") || strings.HasPrefix(name, "pgvector") {
		return "postgres"
	}
	return name
}

// pgDef describes a PostgreSQL container: image repository and tag, with pgvector optional. PostgreSQL 18
// images keep their data below /var/lib/postgresql (a versioned folder), older ones in .../data.
func pgDef(repo, tag, ver string, vector bool) SvcDef {
	vol := "/var/lib/postgresql/data"
	if ver == "18" {
		vol = "/var/lib/postgresql"
	}
	post := [][]string{{"sh", "-c", `psql -U dev -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='%DB%'" | grep -q 1 || createdb -U dev %DB%`}}
	if vector {
		post = append(post, []string{"psql", "-U", "dev", "-d", "%DB%", "-c", "CREATE EXTENSION IF NOT EXISTS vector"})
	}
	return SvcDef{Image: repo + ":" + tag, CPort: 5432, Vol: vol,
		Run:   []string{"-e", "POSTGRES_USER=dev", "-e", "POSTGRES_PASSWORD=dev", "-e", "POSTGRES_DB=%DB%"},
		Ready: []string{"pg_isready", "-U", "dev", "-d", "postgres"}, Post: post,
		Template: "postgres" + ver + map[bool]string{true: "-vector", false: ""}[vector],
		Exp: func(db string, p int) []string {
			return []string{fmt.Sprintf("DATABASE_URL=postgresql://dev:dev@127.0.0.1:%d/%s", p, db), "PGHOST=127.0.0.1", fmt.Sprintf("PGPORT=%d", p), "PGUSER=dev", "PGPASSWORD=dev", "PGDATABASE=" + db}
		}}
}

func SvcLookup(name string) (SvcDef, bool) {
	switch name {
	case "postgres", "postgres17":
		return pgDef("docker.io/library/postgres", "17", "17", false), true
	case "postgres16":
		return pgDef("docker.io/library/postgres", "16", "16", false), true
	case "postgres18":
		return pgDef("docker.io/library/postgres", "18", "18", false), true
	case "pgvector", "pgvector17":
		return pgDef("docker.io/pgvector/pgvector", "pg17", "17", true), true
	case "pgvector16":
		return pgDef("docker.io/pgvector/pgvector", "pg16", "16", true), true
	case "pgvector18":
		return pgDef("docker.io/pgvector/pgvector", "pg18", "18", true), true
	case "mysql":
		return SvcDef{Image: "docker.io/library/mariadb:11", CPort: 3306, Vol: "/var/lib/mysql",
			Run: []string{"-e", "MARIADB_USER=dev", "-e", "MARIADB_PASSWORD=dev", "-e", "MARIADB_DATABASE=%DB%", "-e", "MARIADB_ROOT_PASSWORD=dev"},
			Exp: func(db string, p int) []string {
				return []string{fmt.Sprintf("MYSQL_URL=mysql://dev:dev@127.0.0.1:%d/%s", p, db), "MYSQL_HOST=127.0.0.1", fmt.Sprintf("MYSQL_TCP_PORT=%d", p)}
			}}, true
	case "redis":
		return SvcDef{Image: "docker.io/library/redis:7", CPort: 6379, Vol: "/data",
			Exp: func(db string, p int) []string { return []string{fmt.Sprintf("REDIS_URL=redis://127.0.0.1:%d", p)} }}, true
	case "mongo":
		return SvcDef{Image: "docker.io/library/mongo:8", CPort: 27017, Vol: "/data/db",
			Exp: func(db string, p int) []string {
				return []string{fmt.Sprintf("MONGODB_URL=mongodb://127.0.0.1:%d/%s", p, db)}
			}}, true
	case "minio":
		return SvcDef{Image: "docker.io/minio/minio", CPort: 9000, Vol: "/data", Args: []string{"server", "/data", "--console-address", ":9001"}, XPort: 9001,
			Run: []string{"-e", "MINIO_ROOT_USER=minio", "-e", "MINIO_ROOT_PASSWORD=minio12345"},
			Exp: func(db string, p int) []string {
				return []string{fmt.Sprintf("MINIO_ENDPOINT=http://127.0.0.1:%d", p), "MINIO_ROOT_USER=minio", "MINIO_ROOT_PASSWORD=minio12345"}
			}}, true
	case "rabbitmq":
		return SvcDef{Image: "docker.io/library/rabbitmq:4-management", CPort: 5672, Vol: "/var/lib/rabbitmq", XPort: 15672,
			Exp: func(db string, p int) []string {
				return []string{fmt.Sprintf("AMQP_URL=amqp://guest:guest@127.0.0.1:%d", p)}
			}}, true
	case "mailpit":
		return SvcDef{Image: "docker.io/axllent/mailpit", CPort: 1025, Vol: "/data", XPort: 8025,
			Exp: func(db string, p int) []string {
				return []string{"SMTP_HOST=127.0.0.1", fmt.Sprintf("SMTP_PORT=%d", p)}
			}}, true
	case "nats":
		return SvcDef{Image: "docker.io/library/nats:2", CPort: 4222, Vol: "/data", Args: []string{"-js", "-sd", "/data"},
			Exp: func(db string, p int) []string { return []string{fmt.Sprintf("NATS_URL=nats://127.0.0.1:%d", p)} }}, true
	}
	return SvcDef{}, false
}

// SvcPairs reads "postgres:5432 redis:6380" in order.
func SvcPairs(sp *Space) [][2]string {
	var out [][2]string
	for _, w := range strings.Fields(sp.SvcPorts) {
		if i := strings.IndexByte(w, ':'); i > 0 {
			out = append(out, [2]string{w[:i], w[i+1:]})
		}
	}
	return out
}

func SetSvcPairs(sp *Space, pairs [][2]string) {
	var ws, names []string
	for _, p := range pairs {
		ws = append(ws, p[0]+":"+p[1])
		names = append(names, p[0])
	}
	sp.SvcPorts = strings.Join(ws, " ")
	sp.Services = strings.Join(names, " ")
}

func DBName(spaceName string) string { return strings.ReplaceAll(spaceName, "-", "_") }

// EnvLines are the KEY=VALUE lines the services and the desktop put into the space.
func EnvLines(sp *Space) []string {
	var out []string
	for _, p := range SvcPairs(sp) {
		d, ok := SvcLookup(p[0])
		port, _ := strconv.Atoi(p[1])
		if ok {
			out = append(out, d.Exp(DBName(sp.Name), port)...)
		}
	}
	if sp.Display == "vnc" && sp.DPortInt() > 0 {
		out = append(out, fmt.Sprintf("DISPLAY=:%d", sp.DPortInt()-6080+1))
	}
	return out
}

// DisplayURL is where the desktop of a space is shown.
func DisplayURL(sp *Space) string {
	return fmt.Sprintf("http://127.0.0.1:%s/vnc.html?autoconnect=1&resize=scale", sp.DPort)
}
