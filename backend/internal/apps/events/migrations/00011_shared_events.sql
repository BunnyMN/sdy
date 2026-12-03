-- Арга хэмжээг бүх салбарт нээх (mn.sdy.events 1.8.0).
--
-- Өмнө нь салбар бүрийн арга хэмжээ зөвхөн тухайн салбарт харагддаг байв
-- (tenant бүр RLS-ээр тусгаарлагдсан). Одоо гишүүн бүх салбарын арга хэмжээг
-- харж, өөр салбарынхад «зочин» болж бүртгүүлж, QR-ээр ирцээ бүртгүүлж оноо
-- авна. Хэлэлцүүлэг, санал хураалт, ажил үүрэг, архив зохион байгуулсан
-- салбарынх хэвээр — салбарын шийдвэрт гаднын хүн оролцохгүй.
--
-- Тусгаарлалтыг бөөнөөр нь сулруулаагүй:
--   * events_events-д зөвхөн SELECT-ийн нэмэлт policy (хуваалцсан хоёр салбарын
--     хооронд). Бичих эрх өөрчлөгдөөгүй.
--   * Зочны бичилт (бүртгүүлэх, цуцлах, QR ирц) нь доорх гурван SECURITY
--     DEFINER функцээр л — тус бүр өөрийн шалгалттай, зөвхөн дуудагчийн өөрийн
--     мөрийг хөдөлгөнө. Модуль өөр салбарын нэрийн өмнөөс ажилладаггүй.
--   * Ирц, оролцогчдын нэрс зочинд харагдахгүй — зөвхөн тоо.
--
-- Оноо гишүүний өөрийн салбарт тоологдоно: events_attendance,
-- events_point_entries-д member_tenant_id (оноо авсан үеийн гишүүний салбар)
-- нэмэгдэж, триггер тохируулна. Тэргүүлэгчид, «Миний оноо» үүгээр тоолно.
--
-- Хуваалцах салбар: membership_branch, идэвхтэй, events_sharing_optout-д
-- ороогүй. App Store-ын шалгалтын sandbox (`sdy-app-review`) оролцохгүй —
-- шалгагч жинхэнэ салбаруудын арга хэмжээг харахгүй, гишүүд туршилтынхыг
-- харахгүй.

-- +goose Up

-- ─── Аль салбар хуваалцах вэ ────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS events_sharing_optout (
    tenant_id uuid PRIMARY KEY REFERENCES registry.tenants(id) ON DELETE CASCADE,
    reason varchar(200) NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE events_sharing_optout ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_sharing_optout FORCE ROW LEVEL SECURITY;
-- The platform's invariant for a table with tenant_id. The tenant role has no
-- grant on this table at all; only events_shared() reads it.
DROP POLICY IF EXISTS tenant_isolation ON events_sharing_optout;
CREATE POLICY tenant_isolation ON events_sharing_optout TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);
REVOKE ALL ON events_sharing_optout FROM gerege_nexus_tenant;
INSERT INTO events_sharing_optout (tenant_id, reason)
SELECT id, 'App Store review sandbox' FROM registry.tenants WHERE slug = 'sdy-app-review'
ON CONFLICT (tenant_id) DO NOTHING;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_shared(p_tenant uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT p_tenant IS NOT NULL
       AND EXISTS (SELECT 1 FROM registry.tenants t
                    WHERE t.id = p_tenant AND t.membership_branch AND t.kind = 'organisation'
                      AND t.suspended_at IS NULL AND t.deletion_scheduled_at IS NULL)
       AND NOT EXISTS (SELECT 1 FROM workspace.events_sharing_optout o WHERE o.tenant_id = p_tenant)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_shared(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_shared(uuid) TO gerege_nexus_tenant;

-- Дуудагчийн салбар болон p_tenant хоёулаа хуваалцдаг эсэх (эсвэл ижил салбар).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_visible_tenant(p_tenant uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT p_tenant = NULLIF(current_setting('app.current_tenant', true), '')::uuid
        OR (workspace.events_shared(p_tenant)
            AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid))
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_visible_tenant(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_visible_tenant(uuid) TO gerege_nexus_tenant;

-- ─── Онооны эзэн салбар ─────────────────────────────────────────────────────
ALTER TABLE events_attendance ADD COLUMN IF NOT EXISTS member_tenant_id uuid REFERENCES registry.tenants(id) ON DELETE CASCADE;
UPDATE events_attendance SET member_tenant_id = tenant_id WHERE member_tenant_id IS NULL;
ALTER TABLE events_attendance ALTER COLUMN member_tenant_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_events_attendance_member_tenant ON events_attendance (member_tenant_id, user_id);

ALTER TABLE events_point_entries ADD COLUMN IF NOT EXISTS member_tenant_id uuid REFERENCES registry.tenants(id) ON DELETE CASCADE;
UPDATE events_point_entries SET member_tenant_id = tenant_id WHERE member_tenant_id IS NULL;
ALTER TABLE events_point_entries ALTER COLUMN member_tenant_id SET NOT NULL;
CREATE INDEX IF NOT EXISTS idx_events_points_member_tenant ON events_point_entries (member_tenant_id, user_id, created_at DESC);

-- Мөр бичигдэх бүрт тохируулна; дуудагчийн өгсөн утгыг үл тооно.
--   * Онооны мөр: тухайн салбар дахь энэ арга хэмжээний ирцийн мөрийнх (зочны
--     ирцийн оноо — зочны салбарт); ирцгүй бол (ажил, санал, хорооны шийдвэр)
--     үргэлж тухайн салбар — гишүүн дараа нь шилжсэн ч хуучин ажлын оноо
--     хуучин салбартаа үлдэнэ, засвар нь ч тэнд.
--   * Ирцийн мөр: үйлдэж буй session-ий салбар, хэрэв хүн тэнд идэвхтэй гишүүн
--     бол (зочин өөрийн салбараас; хоёр салбарт гишүүнчлэлтэй хүн — бүртгүүлсэн
--     салбартаа); эс бөгөөс тухайн салбарын гишүүн бол тэр салбар; эс бөгөөс
--     үндсэн гишүүнчлэл.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_set_member_tenant() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE acting uuid := NULLIF(current_setting('app.current_tenant', true), '')::uuid;
        home uuid;
BEGIN
    IF TG_TABLE_NAME = 'events_point_entries' THEN
        SELECT a.member_tenant_id INTO home FROM workspace.events_attendance a
         WHERE a.event_id = NEW.event_id AND a.user_id = NEW.user_id AND a.tenant_id = NEW.tenant_id;
        NEW.member_tenant_id := COALESCE(home, NEW.tenant_id);
        RETURN NEW;
    END IF;
    IF acting IS NOT NULL AND EXISTS (SELECT 1 FROM workspace.memberships m
                WHERE m.tenant_id = acting AND m.user_id = NEW.user_id AND m.active) THEN
        home := acting;
    ELSIF EXISTS (SELECT 1 FROM workspace.memberships m
                WHERE m.tenant_id = NEW.tenant_id AND m.user_id = NEW.user_id AND m.active) THEN
        home := NEW.tenant_id;
    ELSE
        SELECT m.tenant_id INTO home FROM workspace.memberships m
         WHERE m.user_id = NEW.user_id AND m.active
         ORDER BY m.is_primary DESC, m.created_at, m.tenant_id LIMIT 1;
    END IF;
    NEW.member_tenant_id := COALESCE(home, NEW.tenant_id);
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_set_member_tenant() FROM PUBLIC;
DROP TRIGGER IF EXISTS events_attendance_member_tenant ON events_attendance;
CREATE TRIGGER events_attendance_member_tenant BEFORE INSERT ON events_attendance
    FOR EACH ROW EXECUTE FUNCTION workspace.events_set_member_tenant();
DROP TRIGGER IF EXISTS events_points_member_tenant ON events_point_entries;
CREATE TRIGGER events_points_member_tenant BEFORE INSERT ON events_point_entries
    FOR EACH ROW EXECUTE FUNCTION workspace.events_set_member_tenant();

-- member_tenant_id-г дараа нь өөрчлөхгүй.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_keep_member_tenant() RETURNS trigger
LANGUAGE plpgsql AS $fn$
BEGIN
    NEW.member_tenant_id := OLD.member_tenant_id;
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd
DROP TRIGGER IF EXISTS events_attendance_keep_member_tenant ON events_attendance;
CREATE TRIGGER events_attendance_keep_member_tenant BEFORE UPDATE OF member_tenant_id ON events_attendance
    FOR EACH ROW EXECUTE FUNCTION workspace.events_keep_member_tenant();

-- Салбарын нэр — зөвхөн дуудагчид харагдах салбарынх.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_branch_name(p_tenant uuid) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT t.name::text FROM registry.tenants t
     WHERE t.id = p_tenant
       AND (workspace.events_visible_tenant(p_tenant)
            -- The organiser's list names a guest's own branch.
            OR EXISTS (SELECT 1 FROM workspace.events_attendance a
                        WHERE a.member_tenant_id = p_tenant
                          AND a.tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid))
$fn$;
-- +goose StatementEnd

-- ─── Унших эрх ──────────────────────────────────────────────────────────────
-- Хуваалцсан салбаруудын арга хэмжээ (зөвхөн SELECT; бичих нь tenant_isolation).
DROP POLICY IF EXISTS shared_read ON events_events;
CREATE POLICY shared_read ON events_events FOR SELECT TO gerege_nexus_tenant
    USING (workspace.events_shared(tenant_id)
           AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid));

-- Салбар өөрийн гишүүдийн оноо, ирцийг (өөр салбарт авсныг ч) уншина — зочны
-- өөрийн мөр ч ингэж л харагдана. «Хүн өөрийн мөрийг хаана ч» гэж өргөтгөөгүй:
-- өөр салбарын нэрээр ажиллаж буй session-д тэр мөр харагдах ёсгүй.
DROP POLICY IF EXISTS member_read ON events_attendance;
CREATE POLICY member_read ON events_attendance FOR SELECT TO gerege_nexus_tenant
    USING (member_tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);
DROP POLICY IF EXISTS member_read ON events_point_entries;
CREATE POLICY member_read ON events_point_entries FOR SELECT TO gerege_nexus_tenant
    USING (member_tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);

-- ─── Тоо (нэрсгүй) ──────────────────────────────────────────────────────────
-- registered: суудал эзэлсэн (absent биш), attended: ирсэн,
-- members_attended: зохион байгуулсан салбарын гишүүдээс ирсэн (санал өгөх эрхтэй).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_counts(p_event uuid,
    OUT registered integer, OUT attended integer, OUT members_attended integer)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT count(*) FILTER (WHERE a.status <> 'absent')::int,
           count(*) FILTER (WHERE a.status = 'attended')::int,
           count(*) FILTER (WHERE a.status = 'attended' AND a.member_tenant_id = a.tenant_id)::int
      FROM workspace.events_events e
      LEFT JOIN workspace.events_attendance a ON a.event_id = e.id AND a.tenant_id = e.tenant_id
     WHERE e.id = p_event AND workspace.events_visible_tenant(e.tenant_id)
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_counts(uuid) FROM PUBLIC;
-- Зохион байгуулагчийн жагсаалтад зочны нэр, и-мэйл: registry.users-ийн
-- person_isolation зөвхөн тухайн салбарт гишүүнчлэлтэй хүнийг харуулдаг тул
-- зочин нэргүй гарна. Зөвхөн дуудагчийн өөрийн салбарын арга хэмжээн дээрх
-- зочны мөрд хариулна. (И-мэйлийг зохион байгуулагч бус хүнд Go нуудаг.)
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_contact(p_event uuid, p_user uuid,
    OUT name text, OUT email text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
    SELECT u.name::text, u.email::text
      FROM workspace.events_attendance a
      JOIN registry.users u ON u.id = a.user_id
     WHERE a.event_id = p_event AND a.user_id = p_user
       AND a.tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid
       AND a.member_tenant_id <> a.tenant_id
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_guest_contact(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_guest_contact(uuid, uuid) TO gerege_nexus_tenant;

GRANT EXECUTE ON FUNCTION workspace.events_counts(uuid) TO gerege_nexus_tenant;
REVOKE ALL ON FUNCTION workspace.events_branch_name(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_branch_name(uuid) TO gerege_nexus_tenant;

-- ─── Зочны үйлдэл ───────────────────────────────────────────────────────────
-- Гурвуулаа: дуудагч нь өөрийн салбарын хэрэглэх боломжтой гишүүн, арга хэмжээ
-- өөр хуваалцсан салбарынх; арга хэмжээний мөрийг түгжинэ (Go-ийн lockEvent шиг);
-- зөвхөн дуудагчийн өөрийн ирцийн мөрийг хөдөлгөнө. Үр дүнг тогтмол үгээр буцаана.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_event(p_event uuid)
RETURNS workspace.events_events
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        home uuid := NULLIF(current_setting('app.current_tenant', true), '')::uuid;
        ev workspace.events_events;
BEGIN
    IF me IS NULL OR home IS NULL THEN RETURN NULL; END IF;
    SELECT * INTO ev FROM workspace.events_events WHERE id = p_event FOR UPDATE;
    IF NOT FOUND OR ev.tenant_id = home
       OR NOT workspace.events_shared(ev.tenant_id) OR NOT workspace.events_shared(home)
       OR NOT EXISTS (SELECT 1 FROM workspace.memberships m
                       WHERE m.tenant_id = home AND m.user_id = me AND m.active
                         AND m.member_status NOT IN ('suspended','expired','left','alumni')) THEN
        RETURN NULL;
    END IF;
    RETURN ev;
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_guest_event(uuid) FROM PUBLIC;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_register(p_event uuid) RETURNS text
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        ev workspace.events_events;
        mine text; taken integer;
BEGIN
    ev := workspace.events_guest_event(p_event);
    IF ev.id IS NULL THEN RETURN 'not_found'; END IF;
    IF ev.status <> 'planned' THEN RETURN 'closed'; END IF;
    SELECT a.status INTO mine FROM workspace.events_attendance a WHERE a.event_id = p_event AND a.user_id = me;
    IF FOUND THEN RETURN 'already:' || mine; END IF;
    IF ev.capacity IS NOT NULL THEN
        SELECT count(*) INTO taken FROM workspace.events_attendance a
         WHERE a.event_id = p_event AND a.status <> 'absent';
        IF taken >= ev.capacity THEN RETURN 'full'; END IF;
    END IF;
    INSERT INTO workspace.events_attendance (tenant_id, event_id, user_id) VALUES (ev.tenant_id, p_event, me);
    RETURN 'registered';
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_guest_register(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_guest_register(uuid) TO gerege_nexus_tenant;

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
REVOKE ALL ON FUNCTION workspace.events_guest_withdraw(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_guest_withdraw(uuid) TO gerege_nexus_tenant;

-- Цонхыг (эхлэхээс 2 цагийн өмнө – дууссанаас 2 цагийн дараа) Go шалгана;
-- код өөрөө тэр цонхноос гадуур хэзээ ч хүчинтэй байдаггүй.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.events_guest_checkin(p_event uuid, p_code_hash bytea,
    OUT result text, OUT issuer uuid, OUT points integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE me uuid := NULLIF(current_setting('app.current_user', true), '')::uuid;
        ev workspace.events_events;
        mine text; previous integer;
BEGIN
    points := 0;
    ev := workspace.events_guest_event(p_event);
    IF ev.id IS NULL THEN result := 'not_found'; RETURN; END IF;
    SELECT a.status, a.points_awarded INTO mine, previous FROM workspace.events_attendance a
     WHERE a.event_id = p_event AND a.user_id = me AND a.tenant_id = ev.tenant_id FOR UPDATE;
    IF mine = 'attended' THEN result := 'already'; RETURN; END IF;
    IF ev.status <> 'planned' OR mine IS DISTINCT FROM 'registered' THEN result := 'not_registered'; RETURN; END IF;
    SELECT c.issued_by INTO issuer FROM workspace.events_checkin_codes c
     WHERE c.tenant_id = ev.tenant_id AND c.event_id = p_event AND c.code_hash = p_code_hash AND c.expires_at > now();
    IF issuer IS NULL THEN result := 'invalid_code'; RETURN; END IF;
    IF issuer = me THEN result := 'self'; RETURN; END IF;
    UPDATE workspace.events_attendance SET status = 'attended', checked_at = now(), checked_by = me
     WHERE tenant_id = ev.tenant_id AND event_id = p_event AND user_id = me AND status = 'registered';
    IF ev.points_value <> previous THEN
        UPDATE workspace.events_attendance SET points_awarded = ev.points_value
         WHERE tenant_id = ev.tenant_id AND event_id = p_event AND user_id = me;
        INSERT INTO workspace.events_point_entries (tenant_id, event_id, user_id, delta, reason, actor_id)
        VALUES (ev.tenant_id, p_event, me, ev.points_value - previous, 'self.checkin', me);
    END IF;
    points := ev.points_value;
    result := 'attended';
END
$fn$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION workspace.events_guest_checkin(uuid, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION workspace.events_guest_checkin(uuid, bytea) TO gerege_nexus_tenant;

-- ─── Санал хураалтын мэдэгдэл зөвхөн салбарын гишүүдэд ──────────────────────
-- Зочин санал өгөхгүй тул «Санал хураалт эхэллээ» түүнд очихгүй.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.notify_motion_change() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE recipient UUID; heading TEXT;
BEGIN
    IF OLD.status = NEW.status THEN RETURN NEW; END IF;
    heading := CASE
        WHEN NEW.status = 'voting' THEN 'Санал хураалт эхэллээ'
        WHEN NEW.status = 'decided' AND NEW.result = 'approved' THEN 'Асуудал батлагдлаа'
        WHEN NEW.status = 'decided' THEN 'Асуудал батлагдсангүй'
        ELSE NULL END;
    IF heading IS NULL THEN RETURN NEW; END IF;
    FOR recipient IN SELECT user_id FROM workspace.events_attendance
        WHERE tenant_id = NEW.tenant_id AND event_id = NEW.event_id AND status = 'attended'
          AND member_tenant_id = NEW.tenant_id
    LOOP
        PERFORM registry.notify_member(recipient, 'motion:'||NEW.id::text||':'||NEW.status, 'event', heading,
            left(NEW.title, 500), '/module/events/'||NEW.event_id::text||'?workspace='||NEW.tenant_id::text||'#discussion');
    END LOOP;
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd

-- +goose Down
-- Анхаар: буцаахад зочдын ирц, онооны мөр зохион байгуулсан салбарт (tenant_id)
-- үлдэнэ — member_tenant_id-гүй тэдгээр нь тэр салбарын тэргүүлэгчдэд тоологдоно.
-- notify_motion_change-ийг 00005-ийн хэлбэрт буцаана.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION workspace.notify_motion_change() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,workspace,registry AS $fn$
DECLARE recipient UUID; heading TEXT;
BEGIN
    IF OLD.status = NEW.status THEN RETURN NEW; END IF;
    heading := CASE
        WHEN NEW.status = 'voting' THEN 'Санал хураалт эхэллээ'
        WHEN NEW.status = 'decided' AND NEW.result = 'approved' THEN 'Асуудал батлагдлаа'
        WHEN NEW.status = 'decided' THEN 'Асуудал батлагдсангүй'
        ELSE NULL END;
    IF heading IS NULL THEN RETURN NEW; END IF;
    FOR recipient IN SELECT user_id FROM workspace.events_attendance
        WHERE tenant_id = NEW.tenant_id AND event_id = NEW.event_id AND status = 'attended'
    LOOP
        PERFORM registry.notify_member(recipient, 'motion:'||NEW.id::text||':'||NEW.status, 'event', heading,
            left(NEW.title, 500), '/module/events/'||NEW.event_id::text||'?workspace='||NEW.tenant_id::text||'#discussion');
    END LOOP;
    RETURN NEW;
END
$fn$;
-- +goose StatementEnd
DROP FUNCTION IF EXISTS workspace.events_guest_checkin(uuid, bytea);
DROP FUNCTION IF EXISTS workspace.events_guest_withdraw(uuid);
DROP FUNCTION IF EXISTS workspace.events_guest_register(uuid);
DROP FUNCTION IF EXISTS workspace.events_guest_event(uuid);
DROP FUNCTION IF EXISTS workspace.events_counts(uuid);
DROP FUNCTION IF EXISTS workspace.events_guest_contact(uuid, uuid);
DROP POLICY IF EXISTS member_read ON events_point_entries;
DROP POLICY IF EXISTS member_read ON events_attendance;
DROP POLICY IF EXISTS shared_read ON events_events;
DROP TRIGGER IF EXISTS events_attendance_keep_member_tenant ON events_attendance;
DROP FUNCTION IF EXISTS workspace.events_keep_member_tenant();
DROP TRIGGER IF EXISTS events_points_member_tenant ON events_point_entries;
DROP TRIGGER IF EXISTS events_attendance_member_tenant ON events_attendance;
DROP FUNCTION IF EXISTS workspace.events_set_member_tenant();
DROP INDEX IF EXISTS idx_events_points_member_tenant;
ALTER TABLE events_point_entries DROP COLUMN IF EXISTS member_tenant_id;
DROP INDEX IF EXISTS idx_events_attendance_member_tenant;
ALTER TABLE events_attendance DROP COLUMN IF EXISTS member_tenant_id;
DROP FUNCTION IF EXISTS workspace.events_branch_name(uuid);
DROP FUNCTION IF EXISTS workspace.events_visible_tenant(uuid);
DROP FUNCTION IF EXISTS workspace.events_shared(uuid);
DROP TABLE IF EXISTS events_sharing_optout;
