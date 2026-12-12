package core

import "testing"

func TestClampAccountPerHash(t *testing.T) {
	cases := map[int]int{
		-5: accountDefaultWorkersPerHash,
		0:  accountDefaultWorkersPerHash,
		1:  1,
		8:  8,
		10: 10,
		11: accountMaxWorkersPerHash,
		99: accountMaxWorkersPerHash,
	}
	for in, want := range cases {
		if got := clampAccountPerHash(in); got != want {
			t.Errorf("clampAccountPerHash(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestAccountWorkerPlan(t *testing.T) {
	cases := []struct {
		name                       string
		requested, perHash, hashes int
		wantTotal, wantGroupSize   int
	}{
		{"8 на 5 ссылок", 40, 8, 5, 40, 8},
		{"просят больше квоты", 162, 8, 5, 40, 8},
		{"максимум 10 на ссылку", 60, 10, 6, 60, 10},
		{"больше 10 на ссылку не даём", 100, 15, 3, 30, 10},
		{"старый профиль без поля", 4, 0, 2, 4, accountDefaultWorkersPerHash},
		{"одна ссылка", 50, 8, 1, 8, 8},
		{"меньше одной ссылки", 3, 3, 1, 3, 3},
		{"ноль потоков", 0, 8, 3, 1, 8},
		{"нет хешей", 20, 8, 0, 8, 8},
		{"отрицательное на ссылку", 9, -1, 2, 8, accountDefaultWorkersPerHash},
	}
	for _, c := range cases {
		total, groupSize := accountWorkerPlan(c.requested, c.perHash, c.hashes)
		if total != c.wantTotal || groupSize != c.wantGroupSize {
			t.Errorf("%s: accountWorkerPlan(%d, %d, %d) = (%d, %d), want (%d, %d)",
				c.name, c.requested, c.perHash, c.hashes, total, groupSize, c.wantTotal, c.wantGroupSize)
		}
		// Квота: групп не больше, чем ссылок, и ни одна группа не больше 10.
		groups := (total + groupSize - 1) / groupSize
		hashes := c.hashes
		if hashes < 1 {
			hashes = 1
		}
		if groups > hashes || groupSize > accountMaxWorkersPerHash {
			t.Errorf("%s: %d групп по %d на %d ссылок — превышение квоты", c.name, groups, groupSize, hashes)
		}
	}
}

func TestCoreWorkerPlan(t *testing.T) {
	// Обычный режим — кратно 9.
	c := New(Config{Workers: 16, VkAuthMode: "vkcalls"})
	if total, groupSize := c.workerPlan(); total != 9 || groupSize != workersPerGroup {
		t.Errorf("vkcalls plan = (%d, %d), want (9, %d)", total, groupSize, workersPerGroup)
	}

	// Режим аккаунта: 4 ссылки, по 4 потока (дефолт), запрошено 24 → 4 группы по 4.
	c = New(Config{Workers: 24, VkAuthMode: "account", Hashes: []string{"a", "b", "c", "d"}})
	if total, groupSize := c.workerPlan(); total != 16 || groupSize != accountDefaultWorkersPerHash {
		t.Errorf("account plan = (%d, %d), want (16, %d)", total, groupSize, accountDefaultWorkersPerHash)
	}

	// Хешей меньше, чем групп: итог урезается до квоты ссылок.
	c = New(Config{Workers: 90, VkAuthMode: "account", Hashes: []string{"a"}})
	if total, groupSize := c.workerPlan(); total != accountDefaultWorkersPerHash || groupSize != accountDefaultWorkersPerHash {
		t.Errorf("account 1 hash plan = (%d, %d), want (%d, %d)", total, groupSize, accountDefaultWorkersPerHash, accountDefaultWorkersPerHash)
	}
}
