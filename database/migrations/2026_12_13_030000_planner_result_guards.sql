ALTER TABLE planner.runs ADD COLUMN retry_of bigint REFERENCES planner.runs(id);
CREATE FUNCTION planner.protect_card_insert()RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE job_state text;BEGIN SELECT state INTO job_state FROM planner.runs WHERE id=NEW.run_id FOR SHARE;IF job_state IS DISTINCT FROM 'running' THEN RAISE EXCEPTION 'Planner cards can only be frozen by an active run';END IF;RETURN NEW;END $$;
CREATE TRIGGER protect_planner_card_insert BEFORE INSERT ON planner.cards FOR EACH ROW EXECUTE FUNCTION planner.protect_card_insert();
