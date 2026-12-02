// The experts' catalogue lives with the engine (pkg/autoloop/experts.json). Tests
// read it as text to check the suggestions against the real keywords.
declare module '*.json?raw' {
  const text: string
  export default text
}
