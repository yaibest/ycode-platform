import { Link } from 'react-router'
import { useMe } from '../api'
import { useI18n } from '../i18n'
import { CopyField, Section } from '../ui'

export default function Home() {
  const { t } = useI18n()
  const me = useMe()
  const user = me.data?.user
  return (
    <>
      <section className="relative overflow-hidden border-b border-line py-16 md:pt-24 md:pb-20">
        <div aria-hidden="true" className="pointer-events-none absolute inset-0 [mask-image:linear-gradient(to_bottom,#000_40%,transparent)] bg-[radial-gradient(60%_70%_at_78%_30%,rgba(106,165,255,.10),transparent_60%),linear-gradient(var(--color-line)_1px,transparent_1px)] bg-[length:100%_100%,100%_80px]" />
        <div className="wrap relative grid items-end gap-14 lg:grid-cols-[1.25fr_1fr]">
          <div>
            <p className="cap mb-[18px] text-run">{t('home_cap')}</p>
            <h1 className="m-0 mb-[18px] text-[clamp(34px,4.6vw,60px)] leading-[1.06] font-bold tracking-[-.04em] text-balance">{t('home_title')}</h1>
            <p className="m-0 mb-7 max-w-[30em] text-[17px] text-muted">{t('home_lead')}</p>
            <div className="flex flex-wrap gap-3">
              {user ? <Link className="btn btn-go" to="/account">{t('nav_account')} →</Link> : (
                <>
                  <Link className="btn btn-go" to="/login">{t('login')} →</Link>
                  {me.data && me.data.signup !== 'off' && <Link className="btn btn-ghost" to="/signup">{t('signup')}</Link>}
                </>
              )}
            </div>
          </div>
          <div aria-hidden="true" className="min-w-0 border border-line2 bg-[rgba(10,11,13,.8)] px-5 py-[18px] font-mono text-[13px] leading-[1.8] text-[#d6d9de]">
            <div className="truncate"><span className="text-dim">$</span> ycode remote platform import <span className="text-run">ycode://platform/…</span></div>
            <div><span className="text-rev">✓</span> {t('home_term1')}</div>
            <div className="truncate"><span className="text-dim">$</span> ycode remote login <span className="text-run">you@example.com</span></div>
            <div><span className="text-rev">✓</span> {t('home_term2')}</div>
            <div><span className="text-dim">$</span> ycode remote pair</div>
            <div><span className="text-rev">✓</span> ycode://pair/…</div>
          </div>
        </div>
      </section>
      <div className="wrap pt-14 pb-24">
        <Section n="01" cap={t('home_use_cap')} title={t('home_use_title')} lead={t('home_use_lead')}>
          {me.data?.platform.link && <CopyField value={me.data.platform.link} className="mb-6" />}
          <div className="hairgrid md:grid-cols-3">
            {[1, 2, 3].map(i => (
              <div key={i}>
                <p className="cap mb-4 text-[11px] text-run">0{i}</p>
                <h3 className="m-0 mb-2 text-[17px] tracking-[-.01em]">{t(`step${i}_t`)}</h3>
                <p className="m-0 text-[14.5px] text-muted">{t(`step${i}_p`)}</p>
              </div>
            ))}
          </div>
        </Section>
        <Section n="02" cap={t('home_trust_cap')} title={t('home_trust_title')} lead={t('home_trust_lead')}>
          <div className="hairgrid md:grid-cols-3">
            {[1, 2, 3].map(i => (
              <div key={i}>
                <p className="cap mb-3 text-dim">{t(`trust${i}_c`)}</p>
                <p className="m-0 text-muted">{t(`trust${i}_p`)}</p>
              </div>
            ))}
          </div>
        </Section>
      </div>
    </>
  )
}
