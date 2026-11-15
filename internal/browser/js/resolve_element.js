(function (args) {
  // Returns the element itself (as a remote object) so callers can pass it
  // to DOM commands such as DOM.setFileInputFiles.
  return __sm.need(args.selector);
})