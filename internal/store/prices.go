package store

import (
	"errors"
	"time"

	"github.com/alexcolls/claudia/internal/cost"
)

// Prices returns the price table.
func (s *Store) Prices() (cost.Table, error) {
	list, err := collect(s.db, scanPrice, `SELECT model,input,output,cache_read,cache_write,checked_at FROM prices`)
	if err != nil {
		return nil, err
	}
	table := cost.Table{}
	for _, p := range list {
		table[p.Model] = p
	}
	return table, nil
}

func scanPrice(row scanner) (cost.Price, error) {
	var p cost.Price
	err := row.Scan(&p.Model, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite, &p.CheckedAt)
	return p, err
}

// SetPrice adds or replaces a model's price, dated today unless it says otherwise.
func (s *Store) SetPrice(p cost.Price) error {
	if p.Model == "" || p.Input < 0 || p.Output < 0 || p.CacheRead < 0 || p.CacheWrite < 0 {
		return errors.New("a model name and non-negative prices are required")
	}
	if p.CheckedAt == "" {
		p.CheckedAt = time.Now().UTC().Format(time.DateOnly)
	}
	_, err := s.db.Exec(`INSERT INTO prices(model,input,output,cache_read,cache_write,checked_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(model) DO UPDATE SET input=excluded.input,output=excluded.output,cache_read=excluded.cache_read,cache_write=excluded.cache_write,checked_at=excluded.checked_at`,
		p.Model, p.Input, p.Output, p.CacheRead, p.CacheWrite, p.CheckedAt)
	return err
}

// DeletePrice removes a model from the price table.
func (s *Store) DeletePrice(model string) error {
	_, err := s.db.Exec(`DELETE FROM prices WHERE model=?`, model)
	return err
}

// seedPrices fills the table once, so deleting a row sticks.
func (s *Store) seedPrices() error {
	if s.Setting(settingPricesSeeded) == "1" {
		return nil
	}
	for _, p := range cost.Defaults() {
		if err := s.SetPrice(p); err != nil {
			return err
		}
	}
	return s.SetSetting(settingPricesSeeded, "1")
}
