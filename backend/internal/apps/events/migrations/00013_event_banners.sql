-- Арга хэмжээний баннер зураг (mn.sdy.events 1.10.0).
--
-- Зохион байгуулагч арга хэмжээ бүрт нэг зураг оруулна; апп, вэбийн жагсаалт ба
-- дэлгэрэнгүйд харагдана. Зургийг сервер задлаад дахин JPEG болгож (EXIF, GPS
-- байхгүй), урт талыг нь 1600px хүртэл багасгаж хадгална — нэг арга хэмжээнд
-- ~100–300 KB, тиймээс өгөгдлийн санд (профайл зураг шиг).
-- Хуваалцсан салбарын зочин (1.8.0) арга хэмжээ шиг баннерыг ч харна.

-- +goose Up
CREATE TABLE IF NOT EXISTS events_banners (
    event_id uuid PRIMARY KEY REFERENCES events_events(id) ON DELETE CASCADE,
    tenant_id uuid NOT NULL REFERENCES registry.tenants(id) ON DELETE CASCADE,
    content bytea NOT NULL CHECK (length(content) BETWEEN 1 AND 3145728),
    updated_by uuid REFERENCES registry.users(id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_events_banners_tenant ON events_banners (tenant_id);
CREATE INDEX IF NOT EXISTS idx_events_banners_updated_by ON events_banners (updated_by);
ALTER TABLE events_banners ENABLE ROW LEVEL SECURITY;
ALTER TABLE events_banners FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON events_banners;
CREATE POLICY tenant_isolation ON events_banners TO gerege_nexus_tenant
    USING (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.current_tenant', true), '')::uuid);
DROP POLICY IF EXISTS shared_read ON events_banners;
CREATE POLICY shared_read ON events_banners FOR SELECT TO gerege_nexus_tenant
    USING (workspace.events_shared(tenant_id)
           AND workspace.events_shared(NULLIF(current_setting('app.current_tenant', true), '')::uuid));
GRANT SELECT, INSERT, UPDATE, DELETE ON events_banners TO gerege_nexus_tenant;

-- +goose Down
DROP TABLE IF EXISTS events_banners;
