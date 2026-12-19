package gameserver

import (
	"github.com/prometheus/client_golang/prometheus"

	"rf4server/internal/metrics"
)

// 每个主服只写入装配时绑定的注册表，后启动的实例不能接管旧会话的计数器。
type serverMetrics struct {
	requests     *prometheus.CounterVec
	pushes       prometheus.Counter
	pushRejected prometheus.Counter
	fallbacks    *prometheus.CounterVec
}

func newServerMetrics(reg *prometheus.Registry, srv *Server) serverMetrics {
	// 直接读取会话表，避免重连接管、批量退出时还要维护另一份计数。
	reg.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "gameserver_sessions_active", Help: "在线会话数",
	}, func() float64 { return float64(srv.SessionCount()) }))
	return serverMetrics{
		requests:     metrics.NewLabeledCounter(reg, "gameserver_requests_total", "请求数", "cmd"),
		pushes:       metrics.NewCounter(reg, "gameserver_pushes_total", "服务器推送数"),
		pushRejected: metrics.NewCounter(reg, "gameserver_push_rejected_total", "被守卫拒发的推送数"),
		fallbacks:    metrics.NewLabeledCounter(reg, "gameserver_fallbacks_total", "兜底响应数", "kind"),
	}
}
