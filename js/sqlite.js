// Same async facade shape as the worker's. Each callback exclusively owns the
// connection; hostSQL acts synchronously and never calls back into JS.
export function database() {
  let tail = Promise.resolve();
  let closed = false;
  const sql = (op, statement, params = []) => {
    const result = JSON.parse(hostSQL(op, statement, JSON.stringify(params)));
    if (result.error !== undefined) throw new Error(result.error);
    return result.value;
  };
  const queue = fn => {
    const result = tail.then(() => {
      if (closed) throw new Error("database closed");
      return fn();
    });
    tail = result.catch(() => {});
    return result;
  };
  const executor = check => ({
    exec: async query => { check(); sql("run", query); },
    run: async (query, ...params) => { check(); sql("run", query, params); },
    runCounted: async (query, ...params) => { check(); return sql("run", query, params); },
    get: async (query, ...params) => { check(); return sql("query", query, params)[0]; },
    all: async (query, ...params) => { check(); return sql("query", query, params); },
  });
  const direct = executor(() => {});
  return {
    ...Object.fromEntries(Object.entries(direct).map(([name, fn]) => [name, (...args) => queue(() => fn(...args))])),
    transaction: fn => queue(async () => {
      sql("run", "BEGIN IMMEDIATE");
      let active = true;
      try {
        const result = await fn(executor(() => { if (!active) throw new Error("transaction ended"); }));
        active = false;
        sql("run", "COMMIT");
        return result;
      } catch (error) {
        active = false;
        try { sql("run", "ROLLBACK"); }
        catch (rollback) { throw new AggregateError([error, rollback], "SQLite rollback failed"); }
        throw error;
      }
    }),
    close: () => queue(() => { closed = true; }),
  };
}
