package locale

import (
	"fmt"
	"strings"
)

// Notification carries a presentation key and typed parameters. The original
// title and body remain the English fallback, including for pre-i18n rows.
type Notification struct {
	Key       string  `json:"key"`
	Name      string  `json:"name,omitempty"`
	Code      string  `json:"code,omitempty"`
	Value     float64 `json:"value,omitempty"`
	Threshold float64 `json:"threshold,omitempty"`
}

var portugueseConditions = map[string]string{"health": "disponibilidade", "quota": "cota", "CPU": "CPU", "memory": "memória", "disk": "disco"}

// Render never translates host names, operator guidance, or console output.
func (m *Notification) Render(lang, title, body string) (string, string) {
	if m == nil || lang != "pt" {
		return title, body
	}

	condition := portugueseConditions[m.Code]
	if condition == "" {
		condition = m.Code
	}

	switch m.Key {
	case "test":
		return "Notificação de teste", "As notificações do Campfire estão funcionando. Esta mensagem também testa o Apprise quando a entrega externa está configurada."
	case "recovery":
		return m.Name + " — recuperação: " + condition, "A condição de " + condition + " permaneceu normal durante o período de recuperação configurado."
	case "spark.health":
		body = "O Spark está desconectado do Campfire."
	case "server.health":
		body = "O estado ou o monitoramento do servidor está indisponível. Verifique o Spark, o Docker e o estado do servidor."
	case "server.quota":
		body = "Não foi possível verificar a aplicação da cota do sistema de arquivos do jogo com o servidor em execução."
	case "resource":
		body = fmt.Sprintf("Uso de %s: %s%% da alocação do servidor (limite de alerta: %s%%).", condition, decimalPT(m.Value), decimalPT(m.Threshold))
	default:
		return title, body
	}

	return m.Name + " — alerta: " + condition, body
}
func decimalPT(n float64) string { return strings.ReplaceAll(fmt.Sprintf("%.1f", n), ".", ",") }
