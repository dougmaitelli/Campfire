package locale

import "testing"

func TestEmbeddedNotificationTemplates(t *testing.T) {
	m := Notification{Key: "resource", Name: "CPU %s", Code: "memory", Value: 75.2, Threshold: 70}

	title, body := m.Render("pt", "original title", "original body")
	if title != "CPU %s — alerta: memória" || body != "Uso de memória: 75,2% da alocação do servidor (limite de alerta: 70,0%)." {
		t.Fatal(title, body)
	}

	m.Key = "recovery"
	m.Code = "custom %v"

	title, body = m.Render("pt", "original title", "original body")
	if title != "CPU %s — recuperação: custom %v" || body != "A condição de custom %v permaneceu normal durante o período de recuperação configurado." {
		t.Fatal(title, body)
	}

	m.Key = "unknown"

	title, body = m.Render("pt", "original title", "original body")
	if title != "original title" || body != "original body" {
		t.Fatal(title, body)
	}
}
