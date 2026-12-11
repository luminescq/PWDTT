package core

// ═══════════════════════════════════════════════════
// ПЛАН ВОРКЕРОВ ДЛЯ РЕЖИМА АККАУНТА VK
//
// В режиме аккаунта VK у каждой ссылки на звонок свои TURN-креды и своя
// квота VK — 10 relay на одну ссылку (замер qWDTT 02.12.2026). Поэтому
// общий слайдер воркеров нельзя использовать как раньше (кратно 9):
// группа = одна ссылка, и на неё нельзя вешать больше 10 потоков, иначе
// VK отдаёт «Allocation Quota Reached» (486).
//
// Порт qWDTT (go_client/group.go: accountWorkerPlan/clampAccountPerHash).
// ═══════════════════════════════════════════════════

const (
	// accountDefaultWorkersPerHash — по умолчанию 8: 2 relay запаса, пока
	// VK не отпустил соединения, брошенные при смене сети / переподключении.
	accountDefaultWorkersPerHash = 8
	// accountMaxWorkersPerHash — квота VK: 10 relay на ссылку.
	accountMaxWorkersPerHash = 10
)

// clampAccountPerHash приводит «потоков на ссылку» к 1..10; 0 и меньше —
// значение по умолчанию (старые профили/настройки поле не передают).
func clampAccountPerHash(n int) int {
	if n <= 0 {
		return accountDefaultWorkersPerHash
	}
	if n > accountMaxWorkersPerHash {
		return accountMaxWorkersPerHash
	}
	return n
}

// accountWorkerPlan — сколько потоков запускать в режиме аккаунта и по сколько
// в группе. Группа = одна ссылка (WorkerGroup берёт хеш по номеру группы),
// поэтому групп не больше, чем ссылок, и квота ни одной ссылки не превышается.
func accountWorkerPlan(requested, perHash, hashCount int) (total, groupSize int) {
	groupSize = clampAccountPerHash(perHash)
	if hashCount < 1 {
		hashCount = 1
	}
	total = requested
	if max := groupSize * hashCount; total > max {
		total = max
	}
	if total < 1 {
		total = 1
	}
	return total, groupSize
}
