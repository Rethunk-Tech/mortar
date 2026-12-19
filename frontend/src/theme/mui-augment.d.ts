import '@mui/material/Alert'

declare module '@mui/material/Alert' {
  interface AlertPropsVariantOverrides {
    compact: true
  }
}
