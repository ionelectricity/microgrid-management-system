import ContentSection from '../components/content-section'
import {AccountForm} from '../account/account-form'

export default function SettingsProfile() {
  return (
    <ContentSection
      title='Account'
      desc='Update your account settings. Set your preferred timezone.'
    >
      <AccountForm />
    </ContentSection>
  )
}
