// Package storage provides a connection pinned to one Pi Durable SQLite session.
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/MoeForge/moejs"
	_ "modernc.org/sqlite"
)

type Store struct {
	db   *sql.DB
	conn *sql.Conn
	ctx  context.Context
}

func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty SQLite path")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{db, conn, ctx}
	if _, err = conn.ExecContext(ctx, "PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=1000;"); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return errors.Join(s.conn.Close(), s.db.Close()) }

// SQL exchanges JSON scalars only. Transactions span calls on this connection.
func (s *Store) SQL(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
	if len(args) != 3 || !args[0].IsString() || !args[1].IsString() || !args[2].IsString() {
		return moejs.Undefined(), errors.New("expected operation, SQL, JSON arguments")
	}
	value, err := execute(s.ctx, s.conn, args[0].String(), args[1].String(), args[2].String())
	if err == nil {
		data, e := json.Marshal(map[string]any{"value": value})
		if e == nil {
			return moejs.String(string(data)), nil
		}
		err = e
	}
	data, _ := json.Marshal(map[string]string{"error": err.Error()})
	return moejs.String(string(data)), nil
}

func execute(ctx context.Context, conn *sql.Conn, op, statement, params string) (any, error) {
	var args []any
	d := json.NewDecoder(strings.NewReader(params))
	d.UseNumber()
	if err := d.Decode(&args); err != nil {
		return nil, err
	}
	for i, v := range args {
		switch n := v.(type) {
		case nil, string:
		case json.Number:
			if val, err := n.Int64(); err == nil {
				args[i] = val
			} else if val, err := n.Float64(); err == nil {
				args[i] = val
			} else {
				return nil, err
			}
		default:
			return nil, fmt.Errorf("unsupported SQL parameter: %T", n)
		}
	}
	switch op {
	case "run":
		result, err := conn.ExecContext(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		return result.RowsAffected()
	case "query":
		rows, err := conn.QueryContext(ctx, statement, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0)
		for rows.Next() {
			data, targets := make([]any, len(columns)), make([]any, len(columns))
			for i := range data {
				targets[i] = &data[i]
			}
			if err := rows.Scan(targets...); err != nil {
				return nil, err
			}
			row := make(map[string]any, len(columns))
			for i, col := range columns {
				switch v := data[i].(type) {
				case nil, string, float64:
					row[col] = v
				case int64:
					if v < -(1<<53)+1 || v > (1<<53)-1 {
						return nil, fmt.Errorf("SQL integer is not JS-safe: %d", v)
					}
					row[col] = v
				default:
					return nil, fmt.Errorf("unsupported SQL column: %T", v)
				}
			}
			out = append(out, row)
		}
		return out, rows.Err()
	default:
		return nil, fmt.Errorf("unknown SQL op: %s", op)
	}
}
