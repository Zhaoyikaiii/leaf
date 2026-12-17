export default {
  extends: ['stylelint-config-recommended'],
  rules: {
    // Shared button states precede component styles in the viewer stylesheet.
    'no-descending-specificity': null,
  },
}
