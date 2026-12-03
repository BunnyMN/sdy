-- Арга хэмжээний нэмэлт боломжууд (mn.sdy.events 1.9.0) — «Болор сарнай» мэтийн
-- том арга хэмжээнд: хөтөлбөр, зургийн цомгийн холбоос, тасалбарын төлбөр (QPay),
-- ширээний хуваарилалт, сугалааны дугаар ба сугалаа, номинаци ба санал.
--
-- Зохион байгуулагч арга хэмжээ бүрт хэрэгтэйгээ асаана (хоосон/0 = унтраалттай).
-- Зочин (1.8.0) өөрийн ирцийн мөрөөр дамжуулан ширээ, сугалааны дугаар, төлбөрөө
-- харна; номинацид ирц бүртгүүлсэн хэн ч (зочин ч) нэг санал өгнө — SECURITY
-- DEFINER функцээр, 00011-ийн зочны функцүүд шиг.
--
-- Төлбөрийн мөр (events_payments) зөвхөн серверийнх: QPay-ийн нэхэмжлэх үүсгэх,
-- төлөгдснийг QPay-ээс шалгаж баталгаажуулах нь платформын замаар (RLS-ээс гадуур)
-- явна. Tenant role-д эрх огт өгөөгүй — гишүүн «төлсөн» гэж өөрөө бичиж чадахгүй.

-- +goose Up

-- ─── Арга хэмжээний тохиргоо ────────────────────────────────────────────────
ALTER TABLE events_events ADD COLUMN IF NOT EXISTS agenda jsonb NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(agenda) = 'array' AND jsonb_array_length(agenda) <= 100 AND pg_column_size(agenda) <= 65536);
ALTER TABLE events_events ADD COLUMN IF NOT EXISTS photos_url varchar(500) NOT NULL DEFAULT ''
    CHECK (photos_url = '' OR photos_url LIKE 'https://%');
ALTER TABLE events_events ADD COLUMN IF NOT EXISTS ticket_price integer NOT NULL DEFAULT 0
    CHECK (ticket_price BETWEEN 0 AND 100000000);
ALTER TABLE events_events ADD COLUMN IF NOT EXISTS raffle_from integer CHECK (raffle_from BETWEEN 0 AND 999999);
ALTER TABLE events_events ADD COLUMN IF NOT EXISTS raffle_to integer CHECK (raffle_to BETWEEN 0 AND 999999);
-- +goose StatementBegin
DO $$ BEGIN
    ALTER TABLE events_events ADD CONSTRAINT events_raffle_range
        CHECK ((raffle_from IS NULL) = (raffle_to IS NULL) AND (raffle_from IS NULL OR (raffle_to >= raffle_from AND raffle_to - raffle_from < 10000)));
EXCEPTION WHEN duplicate_object THEN NULL; END $$;
-- +goose StatementEnd

-- ─── Хүн бүрийн: ширээ, сугалааны дугаар, төлсөн ────────────────────────────
ALTER TABLE events_attendance ADD COLUMN IF NOT EXISTS seat varchar(32) NOT NULL DEFAULT '';
ALTER TABLE events_attendance ADD COLUMN IF NOT EXISTS raffle_number integer;
ALTER TABLE events_attendance ADD COLUMN IF NOT EXISTS paid_at timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS idx_events_attendance_raffle
    ON events_attendance (event_id, raffle_number) WHERE raffle_number IS NOT NULL;

-- Ирц баталгаажих (attended) мөчид хүрээн дэх хамгийн бага сул дугаарыг олгоно.
-- Ирцийн бүх зам арга хэмжээний мөрийг түгждэг тул давхцахгүй; давхцвал unique
-- индекс татгалзана. Хүрээ дүүрвэл дугааргүй үлдэнэ. Дараа нь «ирээгүй» болсон ч
-- дугаар хэвээр (сугалаанд оролцохгүй — доорх draw нь attended-ийг л авна).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_assign_raffle() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE r_from integer; r_to integer;
BEGIN
    IF NEW.status <> 'attended' OR NEW.raffle_number IS NOT NULL THEN RETURN NEW; END IF;
    SELECT e.raffle_from, e.raffle_to INTO r_from, r_to FROM workspace.events_events e
     WHERE e.id = NEW.event_id AND e.tenant_id = NEW.tenant_id;
    IF r_from IS NULL THEN RETURN NEW; END IF;
    SELECT n INTO NEW.raffle_number FROM generate_series(r_from, r_to) n
     WHERE NOT EXISTS (SELECT 1 FROM workspace.events_attendance a
                        WHERE a.event_id = NEW.event_id AND a.raffle_number = n)
     ORDER BY n LIMIT 1;
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_assign_raffle() FROM PUBLIC;
DROP TRIGGER IF EXISTS events_attendance_raffle ON events_attendance;
CREATE TRIGGER events_attendance_raffle BEFORE INSERT OR UPDATE OF status ON events_attendance
    FOR EACH ROW EXECUTE FUNCTION workspace.events_assign_raffle();

-- Төлсөн бүртгэлийг зочин цуцлахгүй (00011-ийн функцийг өргөтгөнө).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_withdraw(p_event uuid) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        ev workspace.events_events;
        mine text; paid timestamptz;
BEGIN
    ev := workspace.events_guest_event(p_event);
    IF ev.id IS NULL THEN RETURN 'not_found'; END IF;
    IF ev.status <> 'planned' THEN RETURN 'closed'; END IF;
    SELECT a.status, a.paid_at INTO mine, paid FROM workspace.events_attendance a WHERE a.event_id = p_event AND a.user_id = me;
    IF NOT FOUND THEN RETURN 'none'; END IF;
    IF mine <> 'registered' THEN RETURN 'recorded'; END IF;
    IF paid IS NOT NULL THEN RETURN 'paid'; END IF;
    DELETE FROM workspace.events_attendance
     WHERE event_id = p_event AND user_id = me AND tenant_id = ev.tenant_id AND status = 'registered' AND paid_at IS NULL;
    IF NOT FOUND THEN RETURN 'paid'; END IF;
    RETURN 'withdrawn';
END
$fn$;
-- +goose StatementEnd

-- ─── Сугалаа ────────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS events_raffle_draws (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    event_id uuid NOT NULL REFERENCES events_events(id) ON DELETE CASCADE,
    number integer NOT NULL,
    prize varchar(200) NOT NULL DEFAULT '',
    drawn_by uuid NOT NULL REFERENCES registry.users(id),
    drawn_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_raffle_draws_once UNIQUE (event_id, number)
);
CREATE INDEX IF NOT EXISTS idx_events_raffle_draws_tenant ON events_raffle_draws (tenant_id);
CREATE INDEX IF NOT EXISTS idx_events_raffle_draws_drawn_by ON events_raffle_draws (drawn_by);
ALTER TABLE events_raffle_draws ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_raffle_draws FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON events_raffle_draws;
CREATE POLICY tenant_isolation ON events_raffle_draws TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);
-- Хуваалцсан салбарын зочин ялагчдын дугаарыг харна.
DROP POLICY IF EXISTS shared_read ON events_raffle_draws;
CREATE POLICY shared_read ON events_raffle_draws FOR SELECT TO gerege_nexus_tenant
    USING (workspace.events_shared(tenant_id)
           AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid));
GRANT SELECT, INSERT ON events_raffle_draws TO gerege_nexus_tenant;
-- Сугалааны үр дүн засагдахгүй, устгагдахгүй.
REVOKE UPDATE, DELETE ON events_raffle_draws FROM gerege_nexus_tenant;

-- ─── Номинаци ───────────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS events_nominations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    event_id uuid NOT NULL REFERENCES events_events(id) ON DELETE CASCADE,
    title varchar(200) NOT NULL CHECK (btrim(title) <> ''),
    description varchar(2000) NOT NULL DEFAULT '',
    position integer NOT NULL DEFAULT 0,
    status varchar(16) NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','open','closed')),
    created_by uuid NOT NULL REFERENCES registry.users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_events_nominations_event ON events_nominations (event_id, position);
CREATE INDEX IF NOT EXISTS idx_events_nominations_tenant ON events_nominations (tenant_id);
CREATE INDEX IF NOT EXISTS idx_events_nominations_created_by ON events_nominations (created_by);

CREATE TABLE IF NOT EXISTS events_nominees (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    nomination_id uuid NOT NULL REFERENCES events_nominations(id) ON DELETE CASCADE,
    name varchar(200) NOT NULL CHECK (btrim(name) <> ''),
    description varchar(2000) NOT NULL DEFAULT '',
    photo_url varchar(500) NOT NULL DEFAULT '' CHECK (photo_url = '' OR photo_url LIKE 'https://%'),
    position integer NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_events_nominees_nomination ON events_nominees (nomination_id, position);
CREATE INDEX IF NOT EXISTS idx_events_nominees_tenant ON events_nominees (tenant_id);

CREATE TABLE IF NOT EXISTS events_nomination_votes (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    nomination_id uuid NOT NULL REFERENCES events_nominations(id) ON DELETE CASCADE,
    nominee_id uuid NOT NULL REFERENCES events_nominees(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES registry.users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_nomination_votes_once UNIQUE (nomination_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_events_nomination_votes_nominee ON events_nomination_votes (nominee_id);
CREATE INDEX IF NOT EXISTS idx_events_nomination_votes_tenant ON events_nomination_votes (tenant_id);
CREATE INDEX IF NOT EXISTS idx_events_nomination_votes_user ON events_nomination_votes (user_id);

-- +goose StatementBegin
DO $rls$
DECLARE target text;
BEGIN
    FOREACH target IN ARRAY ARRAY['events_nominations', 'events_nominees', 'events_nomination_votes'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', target);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', target);
        EXECUTE format('DROP POLICY IF EXISTS tenant_isolation ON %I', target);
        EXECUTE format($p$CREATE POLICY tenant_isolation ON %I TO gerege_nexus_tenant
            USING (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
            WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)$p$, target);
    END LOOP;
END
$rls$;
-- +goose StatementEnd
-- Номинаци, нэр дэвшигчдийг хуваалцсан салбарын зочин харна (санал бус).
DROP POLICY IF EXISTS shared_read ON events_nominations;
CREATE POLICY shared_read ON events_nominations FOR SELECT TO gerege_nexus_tenant
    USING (status <> 'draft' AND workspace.events_shared(tenant_id)
           AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid));
DROP POLICY IF EXISTS shared_read ON events_nominees;
CREATE POLICY shared_read ON events_nominees FOR SELECT TO gerege_nexus_tenant
    USING (workspace.events_shared(tenant_id)
           AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid)
           AND EXISTS (SELECT 1 FROM events_nominations n WHERE n.id = nomination_id AND n.status <> 'draft'));
GRANT SELECT, INSERT, UPDATE, DELETE ON events_nominations, events_nominees TO gerege_nexus_tenant;
-- Санал зөвхөн events_nomination_vote()-оор; хэн юу өгснийг tenant role уншихгүй.
REVOKE ALL ON events_nomination_votes FROM gerege_nexus_tenant;

-- Санал: дуудагч тухайн арга хэмжээнд ирц баталгаажсан (attended), номинаци нээлттэй,
-- арга хэмжээ дуудагчид харагдах (өөрийн эсвэл хуваалцсан салбар). Нэг удаа;
-- дахин дуудвал өөрчлөхгүй, анхны сонголтыг буцаана.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_nomination_vote(p_event uuid, p_nomination uuid, p_nominee uuid)
RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        nom workspace.events_nominations;
        mine uuid;
BEGIN
    IF me IS NULL THEN RETURN 'not_found'; END IF;
    SELECT * INTO nom FROM workspace.events_nominations WHERE id = p_nomination FOR SHARE;
    IF NOT FOUND OR nom.event_id <> p_event OR nom.status = 'draft' OR NOT workspace.events_visible_tenant(nom.tenant_id) THEN
        RETURN 'not_found';
    END IF;
    IF nom.status <> 'open' OR EXISTS (SELECT 1 FROM workspace.events_events e WHERE e.id = p_event AND e.status = 'cancelled') THEN
        RETURN 'closed';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM workspace.events_nominees n WHERE n.id = p_nominee AND n.nomination_id = p_nomination) THEN
        RETURN 'no_nominee';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM workspace.events_attendance a
                    WHERE a.event_id = nom.event_id AND a.tenant_id = nom.tenant_id
                      AND a.user_id = me AND a.status = 'attended') THEN
        RETURN 'not_attended';
    END IF;
    INSERT INTO workspace.events_nomination_votes (tenant_id, nomination_id, nominee_id, user_id)
    VALUES (nom.tenant_id, p_nomination, p_nominee, me)
    ON CONFLICT (nomination_id, user_id) DO NOTHING;
    SELECT v.nominee_id INTO mine FROM workspace.events_nomination_votes v
     WHERE v.nomination_id = p_nomination AND v.user_id = me;
    IF mine = p_nominee THEN RETURN 'voted'; END IF;
    RETURN 'already';
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_nomination_vote(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_nomination_vote(uuid, uuid, uuid) TO gerege_nexus_tenant;

-- Дуудагчийн өөрийн сонголт (арга хэмжээ бүрийн бүх номинацид).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_my_nomination_votes(p_event uuid)
RETURNS TABLE (nomination_id uuid, nominee_id uuid)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT v.nomination_id, v.nominee_id
      FROM workspace.events_nomination_votes v
      JOIN workspace.events_nominations n ON n.id = v.nomination_id
     WHERE n.event_id = p_event
       AND v.user_id = NULLIF(current_setting('app.current_user', true), '')::uuid
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_my_nomination_votes(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_my_nomination_votes(uuid) TO gerege_nexus_tenant;

-- Нэр дэвшигч бүрийн саналын тоо: хаагдсан номинацид хэнд ч (харагдах бол),
-- нээлттэйд зөвхөн зохион байгуулсан салбарт (Go нь events.manage-ээр нарийсгана).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_nomination_tally(p_nomination uuid)
RETURNS TABLE (nominee_id uuid, votes integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT n.id, (SELECT count(*) FROM workspace.events_nomination_votes v WHERE v.nominee_id = n.id)::int
      FROM workspace.events_nominees n
      JOIN workspace.events_nominations nom ON nom.id = n.nomination_id
     WHERE nom.id = p_nomination
       AND ((nom.status = 'closed' AND workspace.events_visible_tenant(nom.tenant_id))
            OR nom.tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_nomination_tally(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_nomination_tally(uuid) TO gerege_nexus_tenant;

-- Санал өгсөн эсэх (нэр дэвшигчдийг солих/устгахыг хаахад), зөвхөн өөрийн салбарын номинацид.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_nomination_has_votes(p_nomination uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT EXISTS (SELECT 1 FROM workspace.events_nomination_votes v
                    WHERE v.nomination_id = p_nomination
                      AND v.tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_nomination_has_votes(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_nomination_has_votes(uuid) TO gerege_nexus_tenant;

-- ─── Төлбөр (QPay) ──────────────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS events_payments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    event_id uuid NOT NULL REFERENCES events_events(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES registry.users(id) ON DELETE CASCADE,
    amount integer NOT NULL CHECK (amount > 0),
    provider varchar(16) NOT NULL DEFAULT 'qpay',
    invoice_id varchar(128) NOT NULL,
    status varchar(16) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','paid','cancelled')),
    qr_text varchar(2000) NOT NULL DEFAULT '',
    short_url varchar(500) NOT NULL DEFAULT '',
    urls jsonb NOT NULL DEFAULT '[]'::jsonb,
    provider_payment_id varchar(128) NOT NULL DEFAULT '',
    refund_note varchar(200) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    paid_at timestamptz,
    CONSTRAINT events_payments_invoice UNIQUE (provider, invoice_id)
);
CREATE INDEX IF NOT EXISTS idx_events_payments_person ON events_payments (event_id, user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_events_payments_tenant ON events_payments (tenant_id);
CREATE INDEX IF NOT EXISTS idx_events_payments_user ON events_payments (user_id);
-- Нэг хүн хоёр удаа төлж болно (хоёр нэхэмжлэх зэрэг төлсөн): хоёр дахь нь ч «paid»
-- болж бүртгэгдэнэ — зохион байгуулагч төлбөрийн жагсаалтаас буцаан олголтыг харна.
-- refund_note нь registration-гүй (цуцалсны дараа төлсөн) эсвэл давхар төлбөрийг тэмдэглэнэ.
ALTER TABLE events_payments ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_payments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON events_payments;
CREATE POLICY tenant_isolation ON events_payments TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);
-- Төлбөрийн жагсаалтад төлөгчийн нэр, и-мэйл: бүртгэлээ цуцалсан зочин ч (буцаан
-- олгохын тулд). Зөвхөн дуудагчийн салбарт төлбөрийн мөртэй хүнийх.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_payer_contact(p_event uuid, p_user uuid,
    OUT name text, OUT email text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT u.name::text, u.email::text
      FROM registry.users u
     WHERE u.id = p_user
       AND EXISTS (SELECT 1 FROM workspace.events_payments p
                    WHERE p.event_id = p_event AND p.user_id = p_user
                      AND p.tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_payer_contact(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_payer_contact(uuid, uuid) TO gerege_nexus_tenant;
-- Зохион байгуулагч өөрийн арга хэмжээний төлбөрийг уншина; бичих нь зөвхөн сервер.
GRANT SELECT ON events_payments TO gerege_nexus_tenant;
REVOKE INSERT, UPDATE, DELETE ON events_payments FROM gerege_nexus_tenant;

-- +goose Down
DROP FUNCTION IF EXISTS workspace.events_payer_contact(uuid, uuid);
-- events_guest_withdraw-ийг 00011-ийн хэлбэрт буцаана.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_withdraw(p_event uuid) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        ev workspace.events_events;
        mine text;
BEGIN
    ev := workspace.events_guest_event(p_event);
    IF ev.id IS NULL THEN RETURN 'not_found'; END IF;
    IF ev.status <> 'planned' THEN RETURN 'closed'; END IF;
    SELECT a.status INTO mine FROM workspace.events_attendance a WHERE a.event_id = p_event AND a.user_id = me;
    IF NOT FOUND THEN RETURN 'none'; END IF;
    IF mine <> 'registered' THEN RETURN 'recorded'; END IF;
    DELETE FROM workspace.events_attendance
     WHERE event_id = p_event AND user_id = me AND tenant_id = ev.tenant_id AND status = 'registered';
    RETURN 'withdrawn';
END
$fn$;
-- +goose StatementEnd
DROP TABLE IF EXISTS events_payments;
DROP FUNCTION IF EXISTS workspace.events_nomination_tally(uuid);
DROP FUNCTION IF EXISTS workspace.events_nomination_has_votes(uuid);
DROP FUNCTION IF EXISTS workspace.events_my_nomination_votes(uuid);
DROP FUNCTION IF EXISTS workspace.events_nomination_vote(uuid, uuid, uuid);
DROP TABLE IF EXISTS events_nomination_votes;
DROP TABLE IF EXISTS events_nominees;
DROP TABLE IF EXISTS events_nominations;
DROP TABLE IF EXISTS events_raffle_draws;
DROP TRIGGER IF EXISTS events_attendance_raffle ON events_attendance;
DROP FUNCTION IF EXISTS workspace.events_assign_raffle();
DROP INDEX IF EXISTS idx_events_attendance_raffle;
ALTER TABLE events_attendance DROP COLUMN IF EXISTS paid_at;
ALTER TABLE events_attendance DROP COLUMN IF EXISTS raffle_number;
ALTER TABLE events_attendance DROP COLUMN IF EXISTS seat;
ALTER TABLE events_events DROP CONSTRAINT IF EXISTS events_raffle_range;
ALTER TABLE events_events DROP COLUMN IF EXISTS raffle_to;
ALTER TABLE events_events DROP COLUMN IF EXISTS raffle_from;
ALTER TABLE events_events DROP COLUMN IF EXISTS ticket_price;
ALTER TABLE events_events DROP COLUMN IF EXISTS photos_url;
ALTER TABLE events_events DROP COLUMN IF EXISTS agenda;
