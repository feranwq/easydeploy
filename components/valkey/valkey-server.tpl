bind {{.Bind}}
port {{.Config.port}}
protected-mode yes
daemonize no
dir ./
appendonly yes
appendfsync everysec
requirepass {{.Password}}
masterauth {{.Password}}
replica-announce-ip {{.Address}}
replica-announce-port {{.Config.port}}
{{if ne .Address .Primary}}replicaof {{.Primary}} {{.Config.port}}{{end}}
