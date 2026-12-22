//go:build integration

package priceService

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"prime-erp-core/internal/db"
	"prime-erp-core/internal/requestcontext"
	"prime-erp-core/internal/utils"

	"github.com/google/uuid"
	tc "github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"gorm.io/gorm"
)

var pricelistContainer tc.Container

func TestMain(m *testing.M) {
	ctx := context.Background()
	req := tc.ContainerRequest{
		Image:        "postgres:16",
		Env:          map[string]string{"POSTGRES_PASSWORD": "test", "POSTGRES_USER": "test", "POSTGRES_DB": "testdb"},
		ExposedPorts: []string{"5432/tcp"},
		WaitingFor:   wait.ForListeningPort("5432/tcp").WithStartupTimeout(60 * time.Second),
	}
	container, err := tc.GenericContainer(ctx, tc.GenericContainerRequest{ContainerRequest: req, Started: true})
	if err != nil {
		fmt.Printf("failed to start postgres container: %v\n", err)
		os.Exit(1)
	}
	pricelistContainer = container

	host, err := container.Host(ctx)
	if err != nil {
		fmt.Printf("host: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}
	mapped, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		fmt.Printf("port: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}
	os.Setenv("database_gorm_url_prime_erp",
		fmt.Sprintf("postgres://test:test@%s:%s/testdb?sslmode=disable", host, mapped.Port()))

	if err := createPricelistSchema(); err != nil {
		fmt.Printf("failed to create schema: %v\n", err)
		_ = container.Terminate(ctx)
		os.Exit(1)
	}

	code := m.Run()
	_ = pricelistContainer.Terminate(ctx)
	os.Exit(code)
}

// createPricelistSchema mirrors the production price list tables the upload
// path writes to, including the unique indexes its ON CONFLICT clauses need.
func createPricelistSchema() error {
	gormx, err := db.ConnectGORM("prime_erp")
	if err != nil {
		return err
	}
	defer db.CloseGORM(gormx)

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS price_list_group (
			id uuid PRIMARY KEY,
			company_code text, site_code text, group_code text, group_name text,
			price_unit double precision, price_weight double precision,
			before_price_unit double precision, before_price_weight double precision,
			currency text, effective_date timestamp NULL, remark text, group_key text, seq integer,
			create_by text, create_dtm timestamp, update_by text, update_dtm timestamp
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_price_list_group_group_code ON price_list_group(group_code);`,
		`CREATE TABLE IF NOT EXISTS price_list_group_history (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id),
			group_code text, create_dtm timestamp
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_sub_group_history (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id) ON DELETE CASCADE,
			subgroup_key text, create_dtm timestamp,
			is_trading boolean,
			price_unit double precision, extra_price_unit double precision,
			term_price_unit double precision, total_net_price_unit double precision,
			price_weight double precision, extra_price_weight double precision,
			term_price_weight double precision, total_net_price_weight double precision,
			before_price_unit double precision, before_extra_price_unit double precision,
			before_term_price_unit double precision, before_total_net_price_unit double precision,
			before_price_weight double precision, before_extra_price_weight double precision,
			before_term_price_weight double precision, before_total_net_price_weight double precision,
			effective_date timestamp NULL, expiry_date timestamp NULL, remark text,
			create_by text, update_by text, update_dtm timestamp
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_group_key (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id),
			seq integer, code text, value text
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_group_term (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id),
			term_code text,
			pdc double precision, pdc_percent double precision,
			due double precision, due_percent double precision,
			create_by text, create_dtm timestamp, update_by text, update_dtm timestamp
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_group_extra (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id),
			extra_key text, condition_code text, operator text,
			value_int double precision, length_extra_key integer,
			cond_range_min double precision, cond_range_max double precision,
			create_by text, create_dtm timestamp, update_by text, update_dtm timestamp
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_group_extra_key (
			id uuid PRIMARY KEY,
			group_extra_id uuid REFERENCES price_list_group_extra(id),
			seq integer, code text, value text
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_sub_group (
			id uuid PRIMARY KEY,
			price_list_group_id uuid REFERENCES price_list_group(id),
			subgroup_code text, subgroup_key text, is_trading boolean,
			price_unit double precision, extra_price_unit double precision,
			term_price_unit double precision, total_net_price_unit double precision,
			price_weight double precision, extra_price_weight double precision,
			term_price_weight double precision, total_net_price_weight double precision,
			before_price_unit double precision, before_extra_price_unit double precision,
			before_term_price_unit double precision, before_total_net_price_unit double precision,
			before_price_weight double precision, before_extra_price_weight double precision,
			before_term_price_weight double precision, before_total_net_price_weight double precision,
			effective_date timestamp NULL, remark text, udf_json json NULL,
			create_by text, create_dtm timestamp, update_by text, update_dtm timestamp,
			need_recalculate boolean NOT NULL DEFAULT false
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_price_list_sub_group_subgroup_code ON price_list_sub_group(subgroup_code);`,
		`CREATE TABLE IF NOT EXISTS price_list_sub_group_key (
			id uuid PRIMARY KEY,
			sub_group_id uuid REFERENCES price_list_sub_group(id),
			seq integer, code text, value text
		);`,
		`CREATE TABLE IF NOT EXISTS price_list_formulas (
			id uuid PRIMARY KEY,
			formula_code text NOT NULL, name text NOT NULL, uom text NOT NULL,
			formula_type text NOT NULL, expression text NOT NULL,
			params jsonb NOT NULL, rounding integer NOT NULL, create_dtm timestamp NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_price_list_formulas_formula_code ON price_list_formulas(formula_code);`,
		`CREATE TABLE IF NOT EXISTS price_list_subgroup_formulas_map (
			id uuid PRIMARY KEY,
			price_list_subgroup_code text NOT NULL REFERENCES price_list_sub_group(subgroup_code),
			price_list_formulas_code text NOT NULL REFERENCES price_list_formulas(formula_code),
			is_default boolean DEFAULT false, create_dtm timestamp
		);`,
	}
	for _, s := range stmts {
		if err := gormx.Exec(s).Error; err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gormx, err := db.ConnectGORM("prime_erp")
	if err != nil {
		t.Fatalf("db connect: %v", err)
	}
	t.Cleanup(func() { db.CloseGORM(gormx) })
	return gormx
}

func truncateAll(t *testing.T, gormx *gorm.DB) {
	t.Helper()
	err := gormx.Exec(`TRUNCATE price_list_subgroup_formulas_map, price_list_sub_group_key,
		price_list_sub_group, price_list_group_extra_key, price_list_group_extra,
		price_list_group_term, price_list_group_key, price_list_group_history,
		price_list_sub_group_history, price_list_group, price_list_formulas CASCADE`).Error
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

func count(t *testing.T, gormx *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := gormx.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// fullSheets is one group with 2 terms, 3 extras (two sharing extra_key +
// condition_code) and 2 subgroups mapped to 2 master formulas.
func fullSheets() sheets {
	return sheets{
		"price_list_group": groupSheet(
			[]string{testCompany, testSite, "G1", "กลุ่ม 1", "THB", "2026-01-01", "18.5", "18.5", "PG01_1"},
		),
		"price_list_group_term": {
			{"company_code", "site_code", "group_code", "term_code", "pdc", "pdc_percent", "due", "due_percent"},
			{testCompany, testSite, "G1", "T1", "0.19", "1.0%", "0.28", "1.5%"},
			{testCompany, testSite, "G1", "T2", "0.37", "2.0%", "0.56", "3.0%"},
		},
		"price_list_group_extra": {
			{"company_code", "site_code", "group_code", "condition_code", "operator", "value_int", "cond_range_min", "cond_range_max", "PG01"},
			{testCompany, testSite, "G1", "PG06", "to", "0.1", "3.2", "4.5", "PG01_1"},
			{testCompany, testSite, "G1", "PG06", "to", "0.2", "5", "6", "PG01_1"},
			{testCompany, testSite, "G1", "PG06", ">=", "0.3", "6", "", "PG01_2"},
		},
		"price_list_sub_group": subGroupSheet(
			[]string{testCompany, testSite, "G1", "SG01", "PG01_1", "PG02_2"},
			[]string{testCompany, testSite, "G1", "SG02", "PG01_1", "PG02_3"},
		),
		"price_list_formulars": formulaSheet(
			[]string{"", "FM-1", "kg", "kg", "price_calc", "a/b", `{"required":["a"]}`, "2"},
			[]string{"", "FM-2", "pcs", "pcs", "price_calc", "a*b", "", "0"},
		),
		"formulas_map": {
			{"subgroup_code", "formula_code_default", "formula_code_convert"},
			{"SG01", "FM-1", "FM-2"},
			{"SG02", "FM-1", "FM-2"},
		},
	}
}

func uploadFullSheets(t *testing.T, gormx *gorm.DB, replaceAll bool) {
	t.Helper()
	req, err := buildCreatePricelistRequestFromExcel(buildXlsx(t, fullSheets()))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	req.ReplaceAll = replaceAll
	resp, err := CreatePricelist(gormx, *req)
	if err != nil {
		t.Fatalf("CreatePricelist: %v", err)
	}
	if resp.ResponseCode != 0 {
		t.Fatalf("CreatePricelist: %s", resp.Message)
	}
}

func TestCreatePricelist_LoadsEveryRow(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false)

	for table, want := range map[string]int64{
		"price_list_group":                 1,
		"price_list_group_term":            2,
		"price_list_group_extra":           3, // rows sharing extra_key + condition_code must survive
		"price_list_group_extra_key":       3,
		"price_list_sub_group":             2,
		"price_list_sub_group_key":         4,
		"price_list_formulas":              2,
		"price_list_subgroup_formulas_map": 4,
	} {
		if got := count(t, gormx, table); got != want {
			t.Errorf("%s = %d rows, want %d", table, got, want)
		}
	}

	var term struct{ PdcPercent, DuePercent float64 }
	if err := gormx.Table("price_list_group_term").
		Select("pdc_percent, due_percent").Where("term_code = ?", "T1").Scan(&term).Error; err != nil {
		t.Fatalf("scan term: %v", err)
	}
	// มาตรฐานที่ธุรกิจยืนยัน 2026-09-11: pdc_percent / due_percent เก็บเป็นจำนวนเปอร์เซ็นต์
	// (1 = 1%, 0.1 = 0.1%) cell "1.0%"/"1.5%" ของ T1 จึงต้องเก็บเป็น 1 / 1.5 ไม่ใช่ 0.01 / 0.015
	if term.PdcPercent != 1 || term.DuePercent != 1.5 {
		t.Errorf("T1 percents = %+v, want 1 / 1.5", term)
	}

	var values []float64
	if err := gormx.Table("price_list_group_extra").
		Order("value_int").Pluck("value_int", &values).Error; err != nil {
		t.Fatalf("pluck value_int: %v", err)
	}
	if len(values) != 3 || values[0] != 0.1 || values[2] != 0.3 {
		t.Errorf("value_int = %v, want [0.1 0.2 0.3]", values)
	}
}

func TestCreatePricelist_ReuploadIsIdempotent(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false)

	before := map[string]int64{}
	tables := []string{"price_list_group", "price_list_group_term", "price_list_group_extra",
		"price_list_group_extra_key", "price_list_sub_group", "price_list_sub_group_key",
		"price_list_formulas", "price_list_subgroup_formulas_map"}
	for _, tb := range tables {
		before[tb] = count(t, gormx, tb)
	}

	uploadFullSheets(t, gormx, false)

	for _, tb := range tables {
		if got := count(t, gormx, tb); got != before[tb] {
			t.Errorf("%s = %d rows after re-upload, want %d", tb, got, before[tb])
		}
	}
}

func TestCreatePricelist_ReplaceAllWipesOnlyItsOwnScope(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)

	// Stale data: one group in the uploaded scope, one in another site.
	staleID, otherID := uuid.New(), uuid.New()
	now := time.Now()
	for _, g := range []struct {
		id            uuid.UUID
		site, code    string
		subGroupCode  string
		subGroupKeyID uuid.UUID
	}{
		{staleID, testSite, "OLD_GROUP", "OLD_SG", uuid.New()},
		{otherID, "SITE-2", "OTHER_GROUP", "OTHER_SG", uuid.New()},
	} {
		if err := gormx.Table("price_list_group").Create(map[string]any{
			"id": g.id, "company_code": testCompany, "site_code": g.site, "group_code": g.code,
			"create_dtm": now, "update_dtm": now,
		}).Error; err != nil {
			t.Fatalf("seed group: %v", err)
		}
		subID := uuid.New()
		if err := gormx.Table("price_list_sub_group").Create(map[string]any{
			"id": subID, "price_list_group_id": g.id, "subgroup_code": g.subGroupCode,
			"subgroup_key": "OLD", "create_dtm": now, "update_dtm": now,
		}).Error; err != nil {
			t.Fatalf("seed subgroup: %v", err)
		}
		if err := gormx.Table("price_list_sub_group_key").Create(map[string]any{
			"id": g.subGroupKeyID, "sub_group_id": subID, "seq": 1, "code": "PG01", "value": "OLD",
		}).Error; err != nil {
			t.Fatalf("seed subgroup key: %v", err)
		}
		if err := gormx.Table("price_list_group_term").Create(map[string]any{
			"id": uuid.New(), "price_list_group_id": g.id, "term_code": "OLD_T",
			"create_dtm": now, "update_dtm": now,
		}).Error; err != nil {
			t.Fatalf("seed term: %v", err)
		}
		// price_list_group_history has no ON DELETE CASCADE in production, so a
		// replace_all that forgets it fails on the final group delete.
		if err := gormx.Table("price_list_group_history").Create(map[string]any{
			"id": uuid.New(), "price_list_group_id": g.id, "group_code": g.code, "create_dtm": now,
		}).Error; err != nil {
			t.Fatalf("seed group history: %v", err)
		}
		if err := gormx.Table("price_list_sub_group_history").Create(map[string]any{
			"id": uuid.New(), "price_list_group_id": g.id, "subgroup_key": "OLD", "create_dtm": now,
		}).Error; err != nil {
			t.Fatalf("seed subgroup history: %v", err)
		}
	}

	uploadFullSheets(t, gormx, true)

	var staleGroups int64
	if err := gormx.Table("price_list_group").
		Where("group_code = ?", "OLD_GROUP").Count(&staleGroups).Error; err != nil {
		t.Fatalf("count stale: %v", err)
	}
	if staleGroups != 0 {
		t.Errorf("OLD_GROUP still present after replace_all")
	}

	var otherGroups int64
	if err := gormx.Table("price_list_group").
		Where("group_code = ?", "OTHER_GROUP").Count(&otherGroups).Error; err != nil {
		t.Fatalf("count other: %v", err)
	}
	if otherGroups != 1 {
		t.Errorf("OTHER_GROUP (site SITE-2) = %d, want 1 — replace_all must not cross sites", otherGroups)
	}

	// The uploaded content is fully present, and no stale children survive.
	if got := count(t, gormx, "price_list_group"); got != 2 { // G1 + OTHER_GROUP
		t.Errorf("price_list_group = %d, want 2", got)
	}
	if got := count(t, gormx, "price_list_sub_group"); got != 3 { // SG01, SG02 + OTHER_SG
		t.Errorf("price_list_sub_group = %d, want 3", got)
	}
	if got := count(t, gormx, "price_list_group_term"); got != 3 { // T1, T2 + OTHER's OLD_T
		t.Errorf("price_list_group_term = %d, want 3", got)
	}
	for _, tb := range []string{"price_list_group_history", "price_list_sub_group_history"} {
		var n int64
		if err := gormx.Table(tb).Where("price_list_group_id = ?", staleID).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", tb, err)
		}
		if n != 0 {
			t.Errorf("%s still has %d rows for the wiped scope", tb, n)
		}
		if got := count(t, gormx, tb); got != 1 { // only SITE-2's row survives
			t.Errorf("%s = %d rows, want 1", tb, got)
		}
	}
}

// Two subgroups with different subgroup_code may share the same PG combination, so
// they generate the same subgroup_key. Ids used to be handed out per subgroup_key,
// which gave both rows one uuid and broke on price_list_sub_group_pkey.
func TestCreatePricelist_DuplicateSubGroupKeyKeepsBothRows(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)

	sh := fullSheets()
	sh["price_list_sub_group"] = subGroupSheet(
		[]string{testCompany, testSite, "G1", "SG01", "PG01_1", "PG02_2"},
		[]string{testCompany, testSite, "G1", "SG02", "PG01_1", "PG02_2"}, // same key as SG01
	)

	req, err := buildCreatePricelistRequestFromExcel(buildXlsx(t, sh))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	resp, err := CreatePricelist(gormx, *req)
	if err != nil {
		t.Fatalf("CreatePricelist: %v", err)
	}
	if resp.ResponseCode != 0 {
		t.Fatalf("CreatePricelist: %s", resp.Message)
	}

	if got := count(t, gormx, "price_list_sub_group"); got != 2 {
		t.Errorf("price_list_sub_group = %d rows, want 2", got)
	}

	var ids []uuid.UUID
	if err := gormx.Table("price_list_sub_group").Pluck("id", &ids).Error; err != nil {
		t.Fatalf("pluck id: %v", err)
	}
	if len(ids) == 2 && ids[0] == ids[1] {
		t.Errorf("both subgroups share id %s", ids[0])
	}
}

// extra สองแถวที่ PG ชุดเดียวกันมี extra_key ซ้ำกันเสมอ (extra_key gen จากค่า PG01..PG10)
// เดิมคีย์ถูกผูกกลับด้วยสตริง extra_key จึงกองอยู่ที่ extra แถวแรกทั้งหมด แถวที่สองเหลือ 0 คีย์
// จำนวนแถวรวมเท่าเดิม test นับแถวจึงจับไม่ได้ ต้องตรวจการกระจายตัว
//
// รันสองรอบเพื่อคลุมทั้ง insert path และ path ที่ group มีอยู่แล้วใน DB
func TestCreatePricelist_ExtraKeysBindToOwnExtraRow(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)

	for _, round := range []string{"อัปโหลดครั้งแรก", "อัปโหลดซ้ำ"} {
		uploadFullSheets(t, gormx, false)

		var rows []struct {
			ID       uuid.UUID `gorm:"column:id"`
			ExtraKey string    `gorm:"column:extra_key"`
			ValueInt float64   `gorm:"column:value_int"`
			NKeys    int64     `gorm:"column:n_keys"`
		}
		if err := gormx.Table("price_list_group_extra e").
			Select("e.id, e.extra_key, e.value_int, (SELECT count(*) FROM price_list_group_extra_key k WHERE k.group_extra_id = e.id) AS n_keys").
			Order("e.value_int").Scan(&rows).Error; err != nil {
			t.Fatalf("%s: scan: %v", round, err)
		}
		if len(rows) != 3 {
			t.Fatalf("%s: extra = %d แถว ต้องได้ 3", round, len(rows))
		}
		// fullSheets: value_int 0.1 และ 0.2 ใช้ PG01_1 (extra_key ซ้ำ) · 0.3 ใช้ PG01_2
		for _, r := range rows {
			if r.NKeys != 1 {
				t.Errorf("%s: extra value_int=%v extra_key=%q ได้ %d คีย์ ต้องได้ 1 (คีย์ต้องอยู่กับแถวตัวเอง ไม่กองที่แถวแรก)",
					round, r.ValueInt, r.ExtraKey, r.NKeys)
			}
		}

		var mismatched int64
		if err := gormx.Table("price_list_group_extra e").
			Joins("JOIN price_list_group_extra_key k ON k.group_extra_id = e.id").
			Where("k.value <> ALL(string_to_array(e.extra_key, '|'))").Count(&mismatched).Error; err != nil {
			t.Fatalf("%s: count mismatch: %v", round, err)
		}
		if mismatched != 0 {
			t.Errorf("%s: มี %d คีย์ที่ value ไม่ตรงกับ extra_key ของ extra ที่มันสังกัด", round, mismatched)
		}
	}
}

func TestCreatePricelist_PersistsGroupSeq(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)

	upload := func(seq string, replaceAll bool) {
		t.Helper()
		sh := fullSheets()
		sh["price_list_group"] = [][]string{
			{"company_code", "site_code", "group_code", "group_name", "currency", "effective_date", "price_unit", "price_weight", "PG01", "Seq"},
			{testCompany, testSite, "G1", "กลุ่ม 1", "THB", "2026-01-01", "18.5", "18.5", "PG01_1", seq},
		}
		req, err := buildCreatePricelistRequestFromExcel(buildXlsx(t, sh))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		req.ReplaceAll = replaceAll
		if resp, err := CreatePricelist(gormx, *req); err != nil || resp.ResponseCode != 0 {
			t.Fatalf("CreatePricelist: %v %+v", err, resp)
		}
	}
	seqOf := func() *int {
		t.Helper()
		var got *int
		if err := gormx.Raw(`SELECT seq FROM price_list_group WHERE group_code = 'G1'`).Row().Scan(&got); err != nil {
			t.Fatalf("select seq: %v", err)
		}
		return got
	}

	upload("7", true)
	if got := seqOf(); got == nil || *got != 7 {
		t.Fatalf("seq after replace_all = %v, want 7", got)
	}
	upload("", false) // blank Seq must not clobber
	if got := seqOf(); got == nil || *got != 7 {
		t.Fatalf("seq after blank upload = %v, want 7", got)
	}
	upload("3", false)
	if got := seqOf(); got == nil || *got != 3 {
		t.Fatalf("seq after update = %v, want 3", got)
	}
}

// oneSubGroup is a workbook with a single group + subgroup and no create_by column.
func oneSubGroup(group, code, pg2 string) sheets {
	sh := baseSheets()
	sh["price_list_group"] = groupSheet(
		[]string{testCompany, testSite, group, "name", "THB", "2026-01-01", "18.5", "18.5", "PG01_1"},
	)
	sh["price_list_sub_group"] = subGroupSheet(
		[]string{testCompany, testSite, group, code, "PG01_1", pg2},
	)
	sh["formulas_map"] = append(sh["formulas_map"], []string{code, "FM-1", "FM-2"})
	return sh
}

func insertOnlyRequest(t *testing.T, sh sheets) CreatePricelistRequest {
	t.Helper()
	req, err := buildCreatePricelistRequestFromExcel(buildXlsx(t, sh))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	req.InsertOnly = true
	return *req
}

// subGroupSnapshot captures the row, its keys and its formula mappings.
func subGroupSnapshot(t *testing.T, gormx *gorm.DB, code string) string {
	t.Helper()
	var out string
	err := gormx.Raw(`SELECT concat(
		(SELECT to_jsonb(s)::text FROM price_list_sub_group s WHERE subgroup_code = @code),
		(SELECT string_agg(k.id::text || k.code || k.value, ',' ORDER BY k.seq) FROM price_list_sub_group_key k
			JOIN price_list_sub_group s ON s.id = k.sub_group_id WHERE s.subgroup_code = @code),
		(SELECT string_agg(m.id::text || m.price_list_formulas_code, ',' ORDER BY m.price_list_formulas_code)
			FROM price_list_subgroup_formulas_map m WHERE m.price_list_subgroup_code = @code))`,
		sql.Named("code", code)).Scan(&out).Error
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return out
}

func mustCreate(t *testing.T, gormx *gorm.DB, req CreatePricelistRequest) *CreatePricelistResponse {
	t.Helper()
	resp, err := CreatePricelist(gormx, req)
	if err != nil {
		t.Fatalf("CreatePricelist: %v", err)
	}
	return resp
}

func TestCreatePricelist_InsertOnly(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false)

	if resp := mustCreate(t, gormx, insertOnlyRequest(t, oneSubGroup("G1", "SG09", "PG02_9"))); resp.ResponseCode != 0 {
		t.Fatalf("new code: %s", resp.Message)
	}

	before := subGroupSnapshot(t, gormx, "SG01")
	sh := oneSubGroup("G1", "SG02", "PG02_8")
	sh["price_list_sub_group"] = append(sh["price_list_sub_group"],
		[]string{testCompany, testSite, "G1", "SG01", "PG01_2", "PG02_7"},
		[]string{testCompany, testSite, "G1", "SG10", "PG01_2", "PG02_6"},
	)
	resp := mustCreate(t, gormx, insertOnlyRequest(t, sh))
	want := `subgroup_code "SG01", "SG02" already exists in the system.`
	if resp.ResponseCode != 1 || resp.Message != want {
		t.Fatalf("existing code: %d %q, want 1 %q", resp.ResponseCode, resp.Message, want)
	}
	if after := subGroupSnapshot(t, gormx, "SG01"); after != before {
		t.Errorf("existing row changed:\n before %s\n after  %s", before, after)
	}
	if n := count(t, gormx, "price_list_sub_group"); n != 3 {
		t.Errorf("sub groups = %d, want 3 (SG10 rolled back)", n)
	}

	// without insert_only the same file still upserts
	req := insertOnlyRequest(t, sh)
	req.InsertOnly = false
	if resp := mustCreate(t, gormx, req); resp.ResponseCode != 0 {
		t.Fatalf("upsert: %s", resp.Message)
	}
	if after := subGroupSnapshot(t, gormx, "SG01"); after == before {
		t.Errorf("upsert did not update SG01")
	}
}

func TestCreatePricelist_InsertOnlyConcurrent(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false) // master formulas FM-1 / FM-2

	// SHARE lock lets both uploads read but parks their sub_group inserts, so
	// they are guaranteed to be in flight together.
	blocker := gormx.Begin()
	defer blocker.Rollback()
	if err := blocker.Exec("LOCK TABLE price_list_sub_group IN SHARE MODE").Error; err != nil {
		t.Fatalf("lock: %v", err)
	}

	reqs := []CreatePricelistRequest{
		insertOnlyRequest(t, oneSubGroup("GA", "SG09", "PG02_A")),
		insertOnlyRequest(t, oneSubGroup("GB", "SG09", "PG02_B")),
	}
	resps := make([]*CreatePricelistResponse, len(reqs))
	var wg sync.WaitGroup
	for i := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resps[i], _ = CreatePricelist(gormx, reqs[i])
		}()
	}

	var waiting int64
	for deadline := time.Now().Add(10 * time.Second); waiting < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("uploads waiting on lock = %d, want 2", waiting)
		}
		gormx.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)
	}
	blocker.Rollback()
	wg.Wait()

	winner := 0
	if resps[0].ResponseCode != 0 {
		winner = 1
	}
	loser := resps[1-winner]
	want := `subgroup_code "SG09" already exists in the system.`
	if resps[winner].ResponseCode != 0 || loser.ResponseCode != 1 || loser.Message != want {
		t.Fatalf("want exactly one success: %+v / %+v", resps[0], resps[1])
	}

	var values []string
	gormx.Raw(`SELECT k.value FROM price_list_sub_group_key k JOIN price_list_sub_group s ON s.id = k.sub_group_id
		WHERE s.subgroup_code = 'SG09' ORDER BY k.seq`).Scan(&values)
	wantValues := []string{"PG01_1", []string{"PG02_A", "PG02_B"}[winner]}
	if !slices.Equal(values, wantValues) {
		t.Errorf("keys = %v, want winner's %v", values, wantValues)
	}
}

// Codes must be inserted in one fixed order, or two uploads sharing codes can
// deadlock. While the upload waits on MC050 it must not hold any later code yet.
func TestCreatePricelist_InsertsSubGroupsInCodeOrder(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false) // master formulas FM-1 / FM-2
	sh := oneSubGroup("GA", "MC000", "PG02_0")
	for i := 1; i < 100; i++ {
		sh["price_list_sub_group"] = append(sh["price_list_sub_group"],
			[]string{testCompany, testSite, "GA", fmt.Sprintf("MC%03d", i), "PG01_1", fmt.Sprintf("PG02_%d", i)})
	}
	req := insertOnlyRequest(t, sh)

	const insertCodes = `INSERT INTO price_list_sub_group (id, subgroup_code)
		SELECT gen_random_uuid(), 'MC' || lpad(n::text, 3, '0') FROM generate_series(?::int, ?::int) n`
	blocker := gormx.Begin()
	defer blocker.Rollback()
	if err := blocker.Exec(insertCodes, 50, 50).Error; err != nil {
		t.Fatalf("blocker: %v", err)
	}
	done := make(chan *CreatePricelistResponse, 1)
	go func() {
		resp, _ := CreatePricelist(gormx, req)
		done <- resp
	}()
	var waiting int64
	for deadline := time.Now().Add(10 * time.Second); waiting < 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("upload never waited on MC050")
		}
		gormx.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)
	}

	probe := gormx.Begin()
	probe.Exec("SET LOCAL lock_timeout = '500ms'")
	err := probe.Exec(insertCodes, 51, 99).Error
	probe.Rollback()
	blocker.Rollback()
	if resp := <-done; resp.ResponseCode != 0 {
		t.Errorf("upload after release: %s", resp.Message)
	}
	if err != nil {
		t.Errorf("a code after MC050 was inserted first: %v", err)
	}
}

func TestUploadPricelistMultipart_FillsUserAndParsesInsertOnly(t *testing.T) {
	gormx := openTestDB(t)
	truncateAll(t, gormx)
	uploadFullSheets(t, gormx, false)

	upload := func(user string) *CreatePricelistResponse {
		t.Helper()
		body := &bytes.Buffer{}
		w := multipart.NewWriter(body)
		part, err := w.CreateFormFile("files", "p.xlsx")
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		if _, err := io.Copy(part, buildXlsx(t, oneSubGroup("G9", "SG09", "PG02_9"))); err != nil {
			t.Fatalf("copy: %v", err)
		}
		_ = w.WriteField("insert_only", "true")
		_ = w.Close()
		form, err := multipart.NewReader(body, w.Boundary()).ReadForm(1 << 20)
		if err != nil {
			t.Fatalf("read form: %v", err)
		}
		resp, err := UploadPricelistMultipart(requestcontext.WithUser(context.Background(), user),
			utils.MultipartInput{Files: form.File, Form: form.Value})
		if err != nil {
			t.Fatalf("upload: %v", err)
		}
		return resp.(*CreatePricelistResponse)
	}

	if resp := upload("alice"); resp.ResponseCode != 0 {
		t.Fatalf("first upload: %s", resp.Message)
	}
	if resp := upload("bob"); resp.ResponseCode != 1 {
		t.Fatalf("second upload accepted despite insert_only")
	}
	var got string
	gormx.Raw(`SELECT concat_ws('|', g.create_by, g.update_by, s.create_by, s.update_by)
		FROM price_list_sub_group s JOIN price_list_group g ON g.id = s.price_list_group_id
		WHERE s.subgroup_code = 'SG09'`).Scan(&got)
	if got != "alice|alice|alice|alice" {
		t.Errorf("create_by/update_by = %q", got)
	}
}
