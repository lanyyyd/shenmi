package main

import (
	"encoding/json"
	"sync"
	"testing"
)

func TestWalletAmountIsAnExactPositiveInteger(t *testing.T) {
	for _, s := range []string{"4", `"4"`, "9007199254740991"} {
		if _, ok := walletAmount(json.RawMessage(s)); !ok {
			t.Errorf("reject %s", s)
		}
	}
	for _, s := range []string{"1.2", `"3.7"`, "0", "-1", "true", "{}", `"2x"`, "9007199254740992", "null"} {
		if _, ok := walletAmount(json.RawMessage(s)); ok {
			t.Errorf("accept %s", s)
		}
	}
}
func TestWalletTransferRecipientAndRollback(t *testing.T) {
	chatTestApp(t)
	execUpdate("UPDATE users SET nickname='同名' WHERE id IN(12,13)")
	pointsAdd(11, 10, "admin", "", "fixture")
	if _, _, e := walletTransfer(11, "user11", "同名", 2, ""); e == nil {
		t.Fatal("ambiguous recipient")
	}
	if pointsBalance(11) != 10 || pointsBalance(12) != 0 || pointsBalance(13) != 0 {
		t.Fatal("ambiguous transfer changed balances")
	}
	if _, _, e := walletTransfer(11, "user11", "user13", 2, ""); e != nil {
		t.Fatal(e)
	}
	if pointsBalance(11) != 8 || pointsBalance(13) != 2 {
		t.Fatal("precise username")
	}
	if _, e := db.Exec(`CREATE TRIGGER test_incoming_error BEFORE INSERT ON point_logs WHEN NEW.type='transfer_in' BEGIN SELECT RAISE(ABORT,'test'); END`); e != nil {
		t.Fatal(e)
	}
	if _, _, e := walletTransfer(11, "user11", "user12", 5, ""); e == nil {
		t.Fatal("reported success after receipt write failure")
	}
	if pointsBalance(11) != 8 || pointsBalance(12) != 0 || asInt(queryMap("SELECT count(1) AS c FROM point_logs WHERE type='transfer_out'")["c"]) != 1 {
		t.Fatal("failure not rolled back")
	}
}
func TestWalletConcurrentLastItem(t *testing.T) {
	chatTestApp(t)
	pointsAdd(11, 6, "admin", "", "fixture")
	pointsAdd(12, 6, "admin", "", "fixture")
	item := execSQL("INSERT INTO point_items(name,price,stock,created_at) VALUES('final card',6,1,1)")
	var wg sync.WaitGroup
	begin := make(chan struct{})
	out := make(chan error, 2)
	for _, u := range []int64{11, 12} {
		wg.Add(1)
		go func(id int64) { defer wg.Done(); <-begin; _, _, _, err := walletRedeem(id, item); out <- err }(u)
	}
	close(begin)
	wg.Wait()
	close(out)
	n := 0
	for err := range out {
		if err == nil {
			n++
		} else if p, ok := err.(walletProblem); !ok || p.status != 400 || p.text != "库存不足" {
			t.Fatal(err)
		}
	}
	if n != 1 || pointsBalance(11)+pointsBalance(12) != 6 || asInt(queryMap("SELECT count(*) AS n FROM point_redemptions")["n"]) != 1 {
		t.Fatal("expected one valid order")
	}
}
func TestWalletTwoTransfersShareOneBalance(t *testing.T) {
	chatTestApp(t)
	pointsAdd(11, 8, "admin", "", "fixture")
	var wg sync.WaitGroup
	begin := make(chan struct{})
	out := make(chan error, 2)
	for _, s := range []string{"user12", "user13"} {
		wg.Add(1)
		go func(to string) {
			defer wg.Done()
			<-begin
			_, _, e := walletTransfer(11, "user11", to, 8, "")
			out <- e
		}(s)
	}
	close(begin)
	wg.Wait()
	close(out)
	n := 0
	for e := range out {
		if e == nil {
			n++
		} else if p, ok := e.(walletProblem); !ok || p.text != "积分不足" {
			t.Fatal(e)
		}
	}
	if n != 1 || pointsBalance(11) != 0 || pointsBalance(12)+pointsBalance(13) != 8 {
		t.Fatal("transfer balances incorrect")
	}
}
func TestWalletFreeAndFailedCheckout(t *testing.T) {
	chatTestApp(t)
	item := execSQL("INSERT INTO point_items(name,price,stock,created_at) VALUES('free',0,-1,1)")
	if _, id, _, e := walletRedeem(11, item); e != nil || id <= 0 {
		t.Fatalf("free: %v", e)
	}
	if _, e := db.Exec("CREATE TRIGGER fail_order_write BEFORE INSERT ON point_redemptions BEGIN SELECT RAISE(ABORT,'fixture'); END"); e != nil {
		t.Fatal(e)
	}
	item = execSQL("INSERT INTO point_items(name,price,stock,created_at) VALUES('once',3,1,1)")
	pointsAdd(11, 5, "admin", "", "fixture")
	if _, _, _, e := walletRedeem(11, item); e == nil {
		t.Fatal("failed insert reported success")
	}
	if asInt(queryMap("SELECT stock FROM point_items WHERE id=?", item)["stock"]) != 1 || pointsBalance(11) != 5 {
		t.Fatal("rollback missing")
	}
}
