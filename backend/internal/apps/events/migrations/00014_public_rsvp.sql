-- Нийтэд нээлттэй урилгын RSVP.
--
-- Арга хэмжээнд гишүүн биш зочин урина (жишээ нь e-sdy.mn/urilga/... дээрх
-- цахим урилга). Зочин нэвтрэхгүй тул events_attendance-д (registry.users руу
-- заадаг) орж чадахгүй; түүний хариу тусдаа хүснэгтэд нэр, утсаар хадгалагдана.
--
-- events_rsvp_links: зохион байгуулагч арга хэмжээ бүрт нэг холбоос нээнэ.
-- token нь урилгын хаяг (e-sdy.mn/urilga/<token>) — зохион байгуулагч өөрөө
-- сонгоно (жишээ нь silver-rose), эс бөгөөс санамсаргүй үүснэ. Урилгын хуудас
-- үүнийг өөрийн URL-аас уншдаг тул хуудсанд код бичиж дахин deploy хийх
-- шаардлагагүй. Хаяг нь нийтэд харагдах тул нууц биш, хэшлэхгүй — ямар арга
-- хэмжээ, ямар байгууллага гэдгийг нэвтрээгүй хүсэлтээс олох түлхүүр л юм.
-- open=false болговол шинэ хариу хүлээж авахгүй.
--
-- events_rsvps: нэг арга хэмжээнд нэг утасны дугаар нэг мөр; дахин илгээвэл
-- өмнөх хариуг шинэчилнэ.

-- +goose Up
CREATE TABLE IF NOT EXISTS events_rsvp_links (
    event_id   uuid PRIMARY KEY REFERENCES events_events(id) ON DELETE CASCADE,
    tenant_id  uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    token      text NOT NULL CHECK (token ~ '^[a-z0-9][a-z0-9-]{2,63}$'),
    open       boolean NOT NULL DEFAULT true,
    created_by uuid NOT NULL REFERENCES registry.users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_rsvp_links_token UNIQUE (token)
);
CREATE INDEX IF NOT EXISTS idx_events_rsvp_links_tenant ON events_rsvp_links (tenant_id);

CREATE TABLE IF NOT EXISTS events_rsvps (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id  uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    event_id   uuid NOT NULL REFERENCES events_events(id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    phone      text NOT NULL CHECK (phone ~ '^\+?[0-9]{6,15}$'),
    response   varchar(8) NOT NULL CHECK (response IN ('yes', 'plus1', 'no')),
    guests     integer NOT NULL CHECK (guests BETWEEN 0 AND 10),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT events_rsvps_one_per_phone UNIQUE (event_id, phone)
);
CREATE INDEX IF NOT EXISTS idx_events_rsvps_tenant ON events_rsvps (tenant_id);

ALTER TABLE events_rsvp_links ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_rsvp_links FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON events_rsvp_links;
CREATE POLICY tenant_isolation ON events_rsvp_links TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON events_rsvp_links TO gerege_nexus_tenant;

ALTER TABLE events_rsvps ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_rsvps FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON events_rsvps;
CREATE POLICY tenant_isolation ON events_rsvps TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant',true),'')::uuid);
GRANT SELECT, INSERT, UPDATE, DELETE ON events_rsvps TO gerege_nexus_tenant;

-- +goose Down
DROP TABLE IF EXISTS events_rsvps;
DROP TABLE IF EXISTS events_rsvp_links;
