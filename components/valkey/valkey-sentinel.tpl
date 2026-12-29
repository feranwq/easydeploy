bind {{.Bind}}
port {{.Config.sentinelPort}}
protected-mode yes
daemonize no
dir ./
requirepass {{.Password}}
sentinel announce-ip {{.Address}}
sentinel announce-port {{.Config.sentinelPort}}
sentinel monitor {{.Name}} {{.Primary}} {{.Config.port}} {{.Quorum}}
sentinel auth-pass {{.Name}} {{.Password}}
sentinel down-after-milliseconds {{.Name}} {{.Config.downAfterMs}}
sentinel failover-timeout {{.Name}} 30000
sentinel parallel-syncs {{.Name}} 1
