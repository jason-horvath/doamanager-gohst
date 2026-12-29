-- PL/pgSQL EXCEPTION uses a subtransaction even on valid inputs. PostgreSQL
-- parallel workers cannot start one. Run this safe parser in the leader while
-- retaining immutable expression indexes; no global planner switches needed.
ALTER FUNCTION proximity.point(text,text) PARALLEL RESTRICTED;
