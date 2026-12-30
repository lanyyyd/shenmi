package main

// The wallet receipt and the business action it records commit together.
// A checkout starts with a guarded stock update; a transfer obtains the SQLite
// writer lock before resolving its recipient. Avoid read-then-write races and
// don't call global (non-transactional) DB helpers while this transaction is open.
import (
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
)

type walletProblem struct {
	status int
	text   string
}

func (p walletProblem) Error() string { return p.text }

func walletAmount(raw json.RawMessage) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "\"") {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return 0, false
		}
		s = strings.TrimSpace(text)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0 && n <= 9007199254740991
}

func walletEnsure(tx *sql.Tx, id int64) error {
	_, err := tx.Exec("INSERT INTO point_accounts(user_id,balance,updated_at) VALUES (?,0,?) ON CONFLICT(user_id) DO NOTHING", id, nowMs())
	return err
}

func walletPost(tx *sql.Tx, id, delta int64, kind, ref, remark string) (int64, error) {
	if err := walletEnsure(tx, id); err != nil {
		return 0, err
	}
	var balance int64
	// Guard against both overdraft and SQLite widening an overflowing integer to REAL.
	min, max := int64(0), int64(math.MaxInt64)
	if delta < 0 {
		min = -delta
	} else {
		max -= delta
	}
	err := tx.QueryRow(`UPDATE point_accounts SET balance=balance+?,updated_at=?
 WHERE user_id=? AND balance BETWEEN ? AND ? RETURNING balance`, delta, nowMs(), id, min, max).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		if delta < 0 {
			return 0, walletProblem{400, "积分不足"}
		}
		return 0, walletProblem{400, "积分余额已达上限"}
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(`INSERT INTO point_logs(user_id,delta,balance_after,type,ref,remark,created_at) VALUES(?,?,?,?,?,?,?)`, id, delta, balance, kind, ref, remark, nowMs())
	return balance, err
}

func walletRedeem(uid, iid int64) (balance, rid int64, name string, err error) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	var price int64
	err = tx.QueryRow(`UPDATE point_items SET stock=CASE WHEN stock>0 THEN stock-1 ELSE stock END
 WHERE id=? AND active=1 AND stock<>0 RETURNING name,price`, iid).Scan(&name, &price)
	if errors.Is(err, sql.ErrNoRows) {
		var stock int64
		err = tx.QueryRow("SELECT stock FROM point_items WHERE id=? AND active=1", iid).Scan(&stock)
		if errors.Is(err, sql.ErrNoRows) {
			err = walletProblem{404, "商品不存在或已下架"}
		} else if err == nil {
			err = walletProblem{400, "库存不足"}
		}
		return
	}
	if err != nil {
		return
	}
	if price < 0 {
		err = walletProblem{400, "商品积分价格无效"}
		return
	}
	balance, err = walletPost(tx, uid, -price, "redeem", name, "兑换商品")
	if err != nil {
		return
	}
	err = tx.QueryRow(`INSERT INTO point_redemptions(user_id,item_id,item_name,price,status,created_at)
 VALUES(?,?,?,?,'redeemed',?) RETURNING id`, uid, iid, name, price, nowMs()).Scan(&rid)
	if err == nil {
		err = tx.Commit()
	}
	return
}

func walletTransfer(uid int64, from, to string, amount int64, remark string) (balance int64, userName string, err error) {
	tx, err := db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	if err = walletEnsure(tx, uid); err != nil {
		return
	}
	var id, active int64
	err = tx.QueryRow("SELECT id,username,COALESCE(is_active,1) FROM users WHERE username=?", to).Scan(&id, &userName, &active)
	if errors.Is(err, sql.ErrNoRows) {
		var n int
		err = tx.QueryRow("SELECT COUNT(*) FROM (SELECT id FROM users WHERE nickname=? LIMIT 2)", to).Scan(&n)
		if err != nil {
			return
		}
		if n == 0 {
			err = walletProblem{404, "对方用户不存在"}
			return
		}
		if n > 1 {
			err = walletProblem{409, "有多个用户使用此昵称，请填写对方的唯一用户名"}
			return
		}
		err = tx.QueryRow("SELECT id,username,COALESCE(is_active,1) FROM users WHERE nickname=?", to).Scan(&id, &userName, &active)
	}
	if err != nil {
		return
	}
	if id == uid {
		err = walletProblem{400, "不能给自己转账"}
		return
	}
	if active == 0 {
		err = walletProblem{400, "对方账号不可用"}
		return
	}
	if remark == "" {
		remark = "转账"
	}
	balance, err = walletPost(tx, uid, -amount, "transfer_out", userName, remark)
	if err != nil {
		return
	}
	_, err = walletPost(tx, id, amount, "transfer_in", from, remark)
	if err == nil {
		err = tx.Commit()
	}
	return
}
