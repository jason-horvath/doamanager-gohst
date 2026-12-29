-- Exception blocks cannot open subtransactions anywhere inside an active
-- parallel operation, including its leader. Use the function's default UNSAFE
-- classification; KNN/radius expression indexes still serve bounded probes.
ALTER FUNCTION proximity.point(text,text) PARALLEL UNSAFE;
